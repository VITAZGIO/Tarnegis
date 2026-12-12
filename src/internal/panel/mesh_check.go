package panel

// «Доступ → Проверка» на любом сервере сети (ТЗ 31, часть B).
//
// meshd отвечает только про устройства, которые у него есть: на Amsterdam
// проверка MOBILA → WORK_COMP давала «устройство не найдено», потому что оба
// сидят через Frankfurt. Правила и учётные записи общие для всей сети
// (access, acct:), устройства — в общей картине (srvnet_view.go), поэтому
// панель, когда своему meshd ответить нечего, решает сама тем же правилом,
// что и meshd (policy.match / sees в cmd/meshd/main.go): ответ одинаковый
// на всех серверах.
//
// «Устройство не найдено» — только когда устройства нет ни у одного сервера
// сети.

import (
	"context"
	"slices"

	"sshtunnel/internal/meshsvc"
)

const checkUnknown = "unknown device"

// Check — пустят ли устройство from к устройству to на порт port.
func (m *MeshManager) Check(ctx context.Context, netID, from, to string, port int) (meshsvc.CheckResult, error) {
	res, err := m.admin.Check(ctx, netID, from, to, port)
	if err == nil && res.Reason != checkUnknown {
		return res, nil
	}
	// Своему meshd одного из устройств (или всей сети) не видно — ищем в
	// картине всей сети.
	if got, ok := m.checkMerged(ctx, netID, from, to, port); ok {
		return got, nil
	}
	return res, err
}

// checkEnd — одна сторона проверки.
type checkEnd struct {
	user   string
	server bool
	hold   string
}

// checkMerged решает по общей картине сети и общим правилам. ok=false —
// хотя бы одного из устройств нет ни у одного сервера (или проверка не про
// эту сеть).
func (m *MeshManager) checkMerged(ctx context.Context, netID, from, to string, port int) (meshsvc.CheckResult, bool) {
	if port < 0 || port > 65535 || m.net.srv == nil {
		return meshsvc.CheckResult{}, false
	}
	st := m.State(ctx)
	end := func(id string) (checkEnd, bool) {
		for _, nw := range st.Networks {
			if nw.ID != netID {
				continue
			}
			for _, d := range nw.Devices {
				if d.ID != id {
					continue
				}
				e := checkEnd{user: d.User, server: d.Platform == "server"}
				switch {
				case d.Frozen:
					e.hold = "frozen"
				case d.Pending:
					e.hold = "pending"
				}
				if e.server {
					e.user = GroupServers
				}
				return e, true
			}
		}
		// Сервер сети по своему адресу в сети устройств — как в meshd.
		if st.Self != nil && st.Self.IP != "" && id == st.Self.IP {
			return checkEnd{user: GroupServers, server: true}, true
		}
		for _, s := range st.Servers {
			if s.MeshIP != "" && id == s.MeshIP {
				return checkEnd{user: GroupServers, server: true}, true
			}
		}
		return checkEnd{}, false
	}
	f, ok1 := end(from)
	t, ok2 := end(to)
	if !ok1 || !ok2 {
		return meshsvc.CheckResult{}, false
	}
	p := buildPolicy(m.settings.Get().Access, m.net.srv.clients.List())
	return policyCheck(p, f, t, port), true
}

// policyCheck — то же решение, что meshd check (cmd/meshd/main.go).
func policyCheck(p meshsvc.Policy, f, t checkEnd, port int) meshsvc.CheckResult {
	res := meshsvc.CheckResult{Rule: -1, Visible: policySees(p, f.user, t.user)}
	held := f.hold
	if held == "" {
		held = t.hold
	}
	switch {
	case held != "":
		res.Reason, res.Visible = held, false
	case f.server:
		res.Reason = "server cannot initiate"
	case policyPairAllowed(p, f.user, t.user):
		res.Allowed, res.Reason = true, "pair"
	case !p.Enabled && policyDenied(p, f.user, t.user):
		res.Reason = "pair off"
	case !p.Enabled:
		res.Allowed, res.Reason = true, "policy off"
	default:
		res.Rule = policyMatch(p, f.user, t.user, port)
		if res.Rule >= 0 {
			res.Allowed, res.Reason = true, "rule"
		} else if policyDenied(p, f.user, t.user) {
			res.Reason = "pair off"
		} else {
			res.Reason = "no rule"
		}
	}
	return res
}

// GroupHome — пространство хозяина: учётные записи, которые не состоят ни
// в одном пространстве (ТЗ 65, meshd homeGroup).
const GroupHome = "@home"

// policySpaceOf — пространство учётной записи: "" — хозяина (у серверов
// пространства нет вовсе).
func policySpaceOf(p meshsvc.Policy, user string) string {
	if user == GroupServers {
		return ""
	}
	for _, sp := range p.Spaces {
		for _, g := range p.Users[user] {
			if g == sp {
				return sp
			}
		}
	}
	return ""
}

// policyCross — from → to между разными пространствами (как meshd crossSpace).
func policyCross(p meshsvc.Policy, from, to string) bool {
	if !p.Enabled || len(p.Spaces) == 0 || from == GroupServers || to == GroupServers {
		return false
	}
	return policySpaceOf(p, from) != policySpaceOf(p, to)
}

// policyNamesSpace — правило называет пространство: только такое действует
// между пространствами.
func policyNamesSpace(p meshsvc.Policy, r meshsvc.PolicyRule) bool {
	for _, g := range []string{r.From, r.To} {
		if g == GroupHome {
			return true
		}
		for _, sp := range p.Spaces {
			if g == sp {
				return true
			}
		}
	}
	return false
}

func policyMember(p meshsvc.Policy, user, group string) bool {
	if group == GroupAll {
		return true
	}
	if user == GroupServers {
		return group == GroupServers
	}
	if group == GroupHome {
		return policySpaceOf(p, user) == ""
	}
	for _, g := range p.Users[user] {
		if g == group {
			return true
		}
	}
	return false
}

func policyMatch(p meshsvc.Policy, from, to string, port int) int {
	if from == GroupServers {
		return -1
	}
	cross, off := policyCross(p, from, to), policyDenied(p, from, to)
	for i, r := range p.Rules {
		if !policyMember(p, from, r.From) || !policyMember(p, to, r.To) || (cross && !policyNamesSpace(p, r)) || (off && r.Ports == "") {
			continue
		}
		if r.Ports == "" || (port > 0 && meshsvc.PortAllowed(r.Ports, port)) {
			return i
		}
	}
	return -1
}

// policyDenied, policyPairAllowed, policyAllowed, policyShows — клетки сетки
// (ТЗ 73), как meshd denied, pairAllowed, allowed, shows.
func policyDenied(p meshsvc.Policy, from, to string) bool {
	return from != to && slices.Contains(p.Deny, meshsvc.PolicyPair{From: from, To: to})
}

func policyPairAllowed(p meshsvc.Policy, from, to string) bool {
	return p.Enabled && slices.Contains(p.Allow, meshsvc.PolicyPair{From: from, To: to}) && !policyDenied(p, from, to)
}

func policyAllowed(p meshsvc.Policy, from, to string, port int) bool {
	if !p.Enabled {
		return !policyDenied(p, from, to)
	}
	return policyPairAllowed(p, from, to) || policyMatch(p, from, to, port) >= 0
}

func policyShows(p meshsvc.Policy, user string) bool {
	if !p.Enabled || len(p.Spaces) == 0 || user == GroupServers {
		return true
	}
	if sp := policySpaceOf(p, user); sp != "" {
		return !slices.Contains(p.Hide, sp)
	}
	return !p.Grid
}

// policyReach — есть ли правило from → to хоть на какой-нибудь порт.
func policyReach(p meshsvc.Policy, from, to string) bool {
	return policyLinked(p, from, to, policyDenied(p, from, to))
}

// policyLinked — то же; off — клетка снята, считаются только правила с портами.
func policyLinked(p meshsvc.Policy, from, to string, off bool) bool {
	if !p.Enabled {
		return !off
	}
	if policyPairAllowed(p, from, to) {
		return true
	}
	cross := policyCross(p, from, to)
	for _, r := range p.Rules {
		if policyMember(p, from, r.From) && policyMember(p, to, r.To) && (!cross || policyNamesSpace(p, r)) && (!off || r.Ports != "") {
			return true
		}
	}
	return false
}

func policyVisible(p meshsvc.Policy, a, b string) bool {
	return policyLinked(p, a, b, false) || policyLinked(p, b, a, false)
}

// policySees — есть ли b в списке у a: в своём пространстве — как
// policyVisible, в другом — только если a может к b (meshd sees).
func policySees(p meshsvc.Policy, a, b string) bool {
	if a != b && !policyShows(p, a) {
		return policyReach(p, a, b)
	}
	if !policyCross(p, a, b) {
		return policyVisible(p, a, b)
	}
	return policyLinked(p, a, b, false)
}
