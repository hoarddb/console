package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hoarddb/hoarddb-go/ring"
)

// ---- users screen (cluster accounts and roles) ----

type usersModel struct {
	users   []ring.UserInfo
	dropSeq int64
	sel     int
	loading bool
}

type usersMsg struct {
	list ring.UserList
	err  error
}

func loadUsersCmd(client *ring.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		list, err := client.ShowUsers(ctx)
		if err != nil {
			return usersMsg{err: err}
		}
		return usersMsg{list: list}
	}
}

func (m model) handleUsersMsg(msg usersMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.users.loading = false
	if msg.err != nil {
		m.errLine = msg.err.Error()
		return m, nil
	}
	m.users.users = msg.list.Users
	m.users.dropSeq = msg.list.DropSeq
	m.users.sel = clampCursor(m.users.sel, len(m.users.users))
	return m, nil
}

// parseGrants parses a comma-separated list of role@database grants, such as
// "reader@app, writer@logs".
func parseGrants(text string) ([]ring.UserGrant, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	var grants []ring.UserGrant
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		role, db, ok := strings.Cut(part, "@")
		role, db = strings.TrimSpace(role), strings.TrimSpace(db)
		if !ok || role == "" || db == "" {
			return nil, fmt.Errorf("role %q is not role@database (for example reader@app or writer@*)", part)
		}
		grants = append(grants, ring.UserGrant{Role: role, DB: db})
	}
	return grants, nil
}

func formatGrants(grants []ring.UserGrant) string {
	if len(grants) == 0 {
		return "(none)"
	}
	parts := make([]string, len(grants))
	for i, g := range grants {
		parts[i] = g.Role + "@" + g.DB
	}
	return strings.Join(parts, ", ")
}

// rolesGuide is shown in the role dialogs: the built-in roles, what each one
// grants, and how the database scope works.
const rolesGuide = `Built-in roles (format role@database, e.g. reader@app)
  reader             read docs/stores; list, count, search
  writer             reader + insert/update/delete, store writes
  db-manager         writer + create db/buckets, alter/drop buckets
  user-manager       manage users, passwords, grants (store-wide, use @*)
  cluster-manager    nodes/join, alter database, seeding (store-wide, use @*)
  backup-operator    reader + dump/backup (even unreadable buckets)
  restore-operator   restore/import
  root               everything, all databases (administrator)
Scope: a role applies only to the database after @; * means every database.`

func (m model) reloadUsers() (tea.Model, tea.Cmd) {
	m.busy = true
	m.users.loading = true
	return m, m.scoped(loadUsersCmd(m.client))
}

// askNewUser collects a user's name, password and roles, then creates it.
func (m model) askNewUser() (tea.Model, tea.Cmd) {
	return m.openInput("New user", "User name", "", false, func(mm model, name string) (tea.Model, tea.Cmd) {
		name = strings.TrimSpace(name)
		if name == "" {
			mm.errLine = "User name is required."
			return mm, nil
		}
		return mm.askNewUserPassword(name)
	})
}

func (m model) askNewUserPassword(name string) (tea.Model, tea.Cmd) {
	return m.openInput("New user", "Password for "+name, "", true, func(mm model, password string) (tea.Model, tea.Cmd) {
		if password == "" {
			mm.errLine = "Password is required."
			return mm, nil
		}
		return mm.askNewUserRoles(name, password)
	})
}

func (m model) askNewUserRoles(name, password string) (tea.Model, tea.Cmd) {
	prompt := fmt.Sprintf("Roles for %s: comma-separated role@database (e.g. reader@app, writer@logs; empty for none)", name)
	return m.openInputWithGuide("New user", prompt, rolesGuide, "", false, func(mm model, roles string) (tea.Model, tea.Cmd) {
		grants, err := parseGrants(roles)
		if err != nil {
			mm.errLine = err.Error()
			return mm, nil
		}
		client, dropSeq := mm.client, mm.users.dropSeq
		return mm.runWrite(func(ctx context.Context) (string, error) {
			res, err := client.CreateUser(ctx, name, password, grants, dropSeq)
			return "created user " + name + ": " + res.Result, err
		}, model.reloadUsers)
	})
}

func (m model) updateUsers(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	u := &m.users
	switch msg.String() {
	case "?":
		m.overlay = overlayHelp
		return m, nil
	case "esc":
		m.show(screenDatabases)
		m.users = usersModel{}
		return m.selectDatabase(m.dbCursor)
	case "w", "W":
		return m.toggleWriteMode()
	}
	if m.busy {
		return m, nil
	}
	if next, ok := navMove(msg.String(), u.sel, len(u.users), 10); ok {
		u.sel = next
		return m, nil
	}
	switch msg.String() {
	case "r":
		m.errLine = ""
		m.status = ""
		return m.reloadUsers()
	case "up", "k":
		u.sel = moveCursor(u.sel, -1, len(u.users))
	case "down", "j":
		u.sel = moveCursor(u.sel, 1, len(u.users))
	case "n":
		if !m.writeMode {
			return m.denyWrite()
		}
		return m.askNewUser()
	}
	if len(u.users) == 0 {
		return m, nil
	}
	user := u.users[u.sel]
	switch msg.String() {
	case "a":
		if !m.writeMode {
			return m.denyWrite()
		}
		return m.openInput("Change password", fmt.Sprintf("New password for %s", user.Name), "", true,
			func(mm model, password string) (tea.Model, tea.Cmd) {
				if password == "" {
					mm.errLine = "Password is required."
					return mm, nil
				}
				name := user.Name
				return mm.runWrite(func(ctx context.Context) (string, error) {
					res, err := mm.client.AlterUser(ctx, name, ring.UserChange{Password: &password})
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("changed password of %s: %s", name, res.Result), nil
				}, model.reloadUsers)
			})
	case "e":
		if !m.writeMode {
			return m.denyWrite()
		}
		name := user.Name
		enabled := !user.Enabled
		action := "disabled"
		if enabled {
			action = "enabled"
		}
		return m.runWrite(func(ctx context.Context) (string, error) {
			res, err := m.client.AlterUser(ctx, name, ring.UserChange{Enabled: &enabled})
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s user %s: %s", action, name, res.Result), nil
		}, model.reloadUsers)
	case "d":
		if !m.writeMode {
			return m.denyWrite()
		}
		name := user.Name
		return m.openInput("Drop user", fmt.Sprintf("Type the user name %q to confirm dropping it. This cannot be undone.", name), "", false,
			func(mm model, confirm string) (tea.Model, tea.Cmd) {
				if confirm != name {
					mm.errLine = fmt.Sprintf("Confirmation %q does not match %q; nothing was dropped.", confirm, name)
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					res, err := mm.client.DropUser(ctx, name, nil)
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("dropped user %s: %s", name, res.Result), nil
				}, model.reloadUsers)
			})
	case "g":
		if !m.writeMode {
			return m.denyWrite()
		}
		name := user.Name
		return m.openInputWithGuide("Grant role", fmt.Sprintf("Role to grant to %s (role@database, e.g. reader@app)", name), rolesGuide, "", false,
			func(mm model, text string) (tea.Model, tea.Cmd) {
				grants, err := parseGrants(text)
				if err != nil {
					mm.errLine = err.Error()
					return mm, nil
				}
				if len(grants) != 1 {
					mm.errLine = "Grant one role at a time, as role@database."
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					res, err := mm.client.GrantRole(ctx, name, grants[0], nil)
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("granted %s@%s to %s: %s", grants[0].Role, grants[0].DB, name, res.Result), nil
				}, model.reloadUsers)
			})
	case "R":
		if !m.writeMode {
			return m.denyWrite()
		}
		name := user.Name
		initial := ""
		if len(user.Roles) > 0 {
			initial = user.Roles[0].Role + "@" + user.Roles[0].DB
		}
		return m.openInputWithGuide("Revoke role", fmt.Sprintf("Role to revoke from %s (role@database, e.g. reader@app)", name), rolesGuide, initial, false,
			func(mm model, text string) (tea.Model, tea.Cmd) {
				grants, err := parseGrants(text)
				if err != nil {
					mm.errLine = err.Error()
					return mm, nil
				}
				if len(grants) != 1 {
					mm.errLine = "Revoke one role at a time, as role@database."
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					res, err := mm.client.RevokeRole(ctx, name, grants[0], nil)
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("revoked %s@%s from %s: %s", grants[0].Role, grants[0].DB, name, res.Result), nil
				}, model.reloadUsers)
			})
	}
	return m, nil
}

const usersHelp = "↑/↓ move · r refresh · n new · a password · e enable/disable · g grant · R revoke · d drop · w write mode · Esc back"

func (m model) viewUsers() string {
	u := m.users
	header := renderTopBar("", "users", m.addr, m.modeLabel(), m.width)
	footer := m.footer()
	bodyHeight := layoutBodyHeight(m.width, m.height, footer, usersHelp)

	var body string
	switch {
	case u.loading && len(u.users) == 0:
		body = m.spinner.View() + " loading users..."
	case len(u.users) == 0:
		body = dimStyle.Render("No users are listed (this account may not hold user-manager or root).")
	default:
		leftWidth, rightWidth := splitWidths(m.width)
		innerWidth := max(8, rightWidth-2)
		rows := make([]string, len(u.users))
		for i, user := range u.users {
			label := user.Name
			if !user.Enabled {
				label += "  (disabled)"
			}
			rows[i] = label
		}
		left := renderList(rows, u.sel, bodyHeight, leftWidth)

		var right strings.Builder
		if u.sel >= 0 && u.sel < len(u.users) {
			user := u.users[u.sel]
			right.WriteString(labelStyle.Render(truncate(user.Name, innerWidth)) + "\n")
			state := "enabled"
			if !user.Enabled {
				state = "disabled"
			}
			line := func(label, value string) {
				right.WriteString(dimStyle.Render(label+": ") + whiteStyle.Render(truncate(value, innerWidth-lipgloss.Width(label)-2)) + "\n")
			}
			line("status", state)
			line("roles", formatGrants(user.Roles))
			line("revision", fmt.Sprintf("%d", user.Revision))
			line("login generation", fmt.Sprintf("%d", user.LoginGeneration))
			if !user.Created.IsZero() {
				line("created", user.Created.Format(time.RFC3339))
			}
			if !user.PasswordChanged.IsZero() {
				line("password changed", user.PasswordChanged.Format(time.RFC3339))
			}
		}
		body = joinPanes(left, strings.TrimRight(right.String(), "\n"), leftWidth, rightWidth, bodyHeight)
	}
	return renderLayout(m.width, m.height, header, body, footer, usersHelp)
}
