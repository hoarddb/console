package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-go/ring"
)

// ---- node / cluster status screen (read-only) ----

type nodeModel struct {
	desc    ring.NodeDescription
	topo    *ring.Topology
	topoErr error
	hasDesc bool
	loading bool
}

type nodeMsg struct {
	desc    ring.NodeDescription
	topo    *ring.Topology
	topoErr error
	err     error
}

func loadNodeCmd(client *ring.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		desc, err := client.DescribeNode(ctx)
		if err != nil {
			return nodeMsg{err: err}
		}
		topo, err := client.Topology(ctx, nil)
		return nodeMsg{desc: desc, topo: topo, topoErr: err}
	}
}

func (m model) handleNodeMsg(msg nodeMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.node.loading = false
	if msg.err != nil {
		m.errLine = msg.err.Error()
		return m, nil
	}
	m.node.desc = msg.desc
	m.node.topo = msg.topo
	m.node.topoErr = msg.topoErr
	m.node.hasDesc = true
	return m, nil
}

func (m model) reloadNode() (tea.Model, tea.Cmd) {
	m.busy = true
	m.node.loading = true
	return m, m.scoped(loadNodeCmd(m.client))
}

func (m model) updateNode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "?":
		m.overlay = overlayHelp
		return m, nil
	case "esc":
		m.show(screenDatabases)
		m.node = nodeModel{}
		return m.selectDatabase(m.dbCursor)
	case "w", "W":
		return m.toggleWriteMode()
	}
	if m.busy {
		return m, nil
	}
	if msg.String() == "r" {
		m.errLine = ""
		m.status = ""
		return m.reloadNode()
	}
	return m, nil
}

func humanUptime(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	days := int(d / (24 * time.Hour))
	d -= time.Duration(days) * 24 * time.Hour
	hours := int(d / time.Hour)
	d -= time.Duration(hours) * time.Hour
	mins := int(d / time.Minute)
	d -= time.Duration(mins) * time.Minute
	secs := int(d / time.Second)
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm %ds", hours, mins, secs)
	}
	return fmt.Sprintf("%dm %ds", mins, secs)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for n/div >= unit && exp < 5 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

const nodeHelp = "r refresh · w write mode · Esc back · ? help"

func (m model) viewNode() string {
	header := renderTopBar("", "node / cluster", m.addr, m.modeLabel(), m.width)
	footer := m.footer()
	bodyHeight := layoutBodyHeight(m.width, m.height, footer, nodeHelp)

	if m.node.loading && !m.node.hasDesc {
		return renderLayout(m.width, m.height, header, m.spinner.View()+" loading node status...", footer, nodeHelp)
	}
	n := m.node.desc
	var lines []string
	add := func(label, value string) {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("%-18s", label))+whiteStyle.Render(value))
	}
	add("node id", n.NodeID)
	add("version", n.Version)
	add("uptime", humanUptime(n.UptimeMS))
	serving := n.Serving
	if serving == "" {
		serving = "ok"
	}
	add("serving", serving)
	add("member state", n.MemberState)
	add("members / voters", fmt.Sprintf("%d / %d", n.Members, n.Voters))
	add("leader", n.Leader)
	add("epoch", fmt.Sprintf("%d", n.Epoch))
	add("default RF", fmt.Sprintf("%d", n.DefaultRF))
	if n.ClusterVersion > 0 {
		add("cluster version", fmt.Sprintf("%d", n.ClusterVersion))
	}
	if n.StateRange != "" {
		add("state range", n.StateRange)
	}
	if n.KeyID != "" {
		add("key id", n.KeyID)
	}
	if n.CatchUp != nil {
		lines = append(lines, "")
		lines = append(lines, titleStyle.Render("catch-up"))
		caught := "unknown"
		if n.CatchUp.Checked {
			if n.CatchUp.CaughtUp() {
				caught = "yes"
			} else {
				caught = "no"
			}
		}
		add("caught up", caught)
		add("pairs behind", fmt.Sprintf("%d", n.CatchUp.PairsBehind))
		add("held", fmt.Sprintf("%d", n.CatchUp.Held))
		add("seeding", fmt.Sprintf("%d", n.CatchUp.Seeding))
	}
	if n.Host != nil {
		lines = append(lines, "")
		lines = append(lines, titleStyle.Render("host"))
		if n.Host.CPUs > 0 {
			add("cpus", fmt.Sprintf("%d", n.Host.CPUs))
		}
		if n.Host.MemTotal > 0 {
			add("memory", fmt.Sprintf("%s used of %s", humanBytes(n.Host.MemUsed), humanBytes(n.Host.MemTotal)))
		}
		if n.Host.Load != nil {
			add("load", fmt.Sprintf("%.2f %.2f %.2f", n.Host.Load.One, n.Host.Load.Five, n.Host.Load.Fifteen))
		}
	}
	if t := m.node.topo; t != nil && len(t.Members) > 0 {
		lines = append(lines, "")
		lines = append(lines, titleStyle.Render("topology members"))
		for _, member := range t.Members {
			role := "member"
			if member.Voter {
				role = "voter"
			}
			lines = append(lines, textStyle.Render(fmt.Sprintf("  %-24s %-18s %-7s %s", member.ID, member.Addr, member.State, role)))
		}
	}
	if err := m.node.topoErr; err != nil {
		lines = append(lines, "", errStyle.Render("topology unavailable: "+err.Error()))
	}
	if len(lines) > bodyHeight {
		lines = lines[:bodyHeight]
	}
	return renderLayout(m.width, m.height, header, strings.Join(lines, "\n"), footer, nodeHelp)
}
