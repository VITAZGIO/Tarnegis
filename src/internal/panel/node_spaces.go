package panel

// Хост плагинов и пространства (ТЗ 67): место данных по пространствам,
// данные удалённых пространств, устройства в доступе к зеркальным папкам —
// по пространствам (хозяйское первым). Сами данные делит хост плагинов
// (internal/node) по id пространства, который называет meshd.

import (
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"

	"sshtunnel/internal/nodeapi"
)

// NodeSpace — данные пространства в одной сети на сервере.
type NodeSpace struct {
	ID   string `json:"id"` // "" — хозяйское
	Name string `json:"name,omitempty"`
	Home bool   `json:"home,omitempty"`
	// Gone — пространства уже нет, данные оставлены при удалении.
	Gone           bool  `json:"gone,omitempty"`
	UsedBytes      int64 `json:"usedBytes"` // буфер, общая папка, машины, копии
	FilesBytes     int64 `json:"filesBytes"`
	ClipboardBytes int64 `json:"clipboardBytes"`
	ClipboardItems int   `json:"clipboardItems"`
	MachinesBytes  int64 `json:"machinesBytes"`
	// BackupBytes — последние версии резервных копий устройств пространства
	// (копии лежат по владельцу, не по пространству).
	BackupBytes int64 `json:"backupBytes"`
}

// spaceOfUser — пространство учётной записи (SSH-пользователь): имя, ""
// — хозяйское.
func spaceOfUser(a AccessSettings, clients []Client, user string) string {
	if user == "" {
		return ""
	}
	for _, c := range clients {
		if c.Username == user {
			return spaceOfGroups(a, c.Groups)
		}
	}
	return ""
}

// nodeSpaces — по id сети: пространства с местом их данных. Хозяйское
// первым, дальше нынешние по порядку, дальше удалённые с данными. Сеть без
// пространств и без чужих данных — не попадает.
func nodeSpaces(a AccessSettings, clients []Client, nets []MeshNetwork, st *nodeapi.State) map[string][]NodeSpace {
	out := map[string][]NodeSpace{}
	if st == nil {
		return out
	}
	ids, baseID := a.dataIDs()
	nameOf := map[string]string{}
	for name, id := range ids {
		nameOf[id] = name
	}
	userOf := map[string]string{} // id устройства в meshd → учётная запись
	for _, n := range nets {
		for _, d := range n.Devices {
			userOf[d.ID] = d.User
		}
	}
	for _, nn := range st.Networks {
		if len(a.Spaces) == 0 && len(nn.Spaces) <= 1 {
			continue
		}
		home := a.homeName()
		if home == "" {
			home = defaultHome // пространства убраны, остались данные удалённых
		}
		list := []NodeSpace{{ID: baseID, Name: home, Home: true}}
		idx := map[string]int{baseID: 0}
		for _, sp := range a.Spaces {
			idx[ids[sp]] = len(list)
			list = append(list, NodeSpace{ID: ids[sp], Name: sp})
		}
		spaces := nn.Spaces
		if len(spaces) == 0 {
			// Хост старый или пространств с данными нет — всё хозяйское.
			u := nodeapi.SpaceUse{FilesBytes: nn.FilesBytes, Clipboard: nn.Clipboard}
			if nn.Machines != nil {
				u.MachinesBytes = nn.Machines.Bytes
			}
			u.UsedBytes = u.FilesBytes + u.Clipboard.Bytes + u.MachinesBytes
			spaces = []nodeapi.SpaceUse{u}
		}
		for _, u := range spaces {
			i, ok := idx[u.ID]
			if !ok {
				i = len(list)
				idx[u.ID] = i
				list = append(list, NodeSpace{ID: u.ID, Gone: true})
			}
			e := &list[i]
			e.FilesBytes, e.ClipboardBytes, e.ClipboardItems, e.MachinesBytes = u.FilesBytes, u.Clipboard.Bytes, u.Clipboard.Items, u.MachinesBytes
			e.UsedBytes += u.UsedBytes
		}
		for _, b := range nn.Backups {
			sp := spaceOfUser(a, clients, userOf[b.Device])
			at := 0 // неизвестное устройство — в базовой
			if sp != "" {
				at = idx[ids[sp]]
			}
			e := &list[at]
			e.BackupBytes += b.Bytes
			e.UsedBytes += b.Bytes
		}
		if len(a.Spaces) == 0 && !slices.ContainsFunc(list, func(s NodeSpace) bool { return s.Gone }) {
			continue
		}
		out[nn.ID] = list
	}
	return out
}

// spaceNodeAccess — устройствам доступа к папкам — имя пространства и
// порядок: хозяйское первым, дальше пространства по порядку (как у
// устройства-владельца папки, ТЗ 66).
func spaceNodeAccess(access map[string][]NodeDevice, a AccessSettings, clients []Client) {
	if len(a.Spaces) == 0 {
		return
	}
	order := map[string]int{"": 0}
	for i, sp := range a.Spaces {
		order[sp] = i + 1
	}
	for net, list := range access {
		for i := range list {
			if sp := spaceOfUser(a, clients, list[i].User); sp != "" {
				list[i].Space = sp
			} else if !list[i].Gone {
				list[i].Space = a.homeName()
				list[i].HomeSpace = true
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			si, sj := spaceRank(order, list[i]), spaceRank(order, list[j])
			return si < sj
		})
		access[net] = list
	}
}

func spaceRank(order map[string]int, d NodeDevice) int {
	if d.Gone {
		return len(order) + 1
	}
	if d.HomeSpace {
		return 0
	}
	if r, ok := order[d.Space]; ok {
		return r
	}
	return len(order)
}

// handleNodeSpaceDelete — POST /api/node/space/delete {"net","space"}:
// стереть данные пространства, которого уже нет (net "" — во всех сетях
// хоста). Данные нынешнего пространства так не стираются.
func (s *Server) handleNodeSpaceDelete(w http.ResponseWriter, r *http.Request) {
	var req nodeapi.SpaceReq
	if !decodePost(w, r, &req) {
		return
	}
	if err := checkGoneSpace(s.settingsAccess(), req.Space); err != nil {
		replyErr(w, err, nil)
		return
	}
	replyErr(w, s.node.DeleteSpace(r.Context(), req), map[string]bool{"ok": true})
}

func (s *Server) settingsAccess() AccessSettings {
	if s.settings == nil {
		return AccessSettings{}
	}
	return s.settings.Get().Access
}

// checkGoneSpace — стирать можно только данные пространства, которого нет.
func checkGoneSpace(a AccessSettings, id string) error {
	if id == "" || !validSpaceID(id) {
		return errors.New("неверный id пространства")
	}
	ids, baseID := a.dataIDs()
	if id == baseID {
		return errors.New("это данные базовой сети — они так не стираются")
	}
	for name, x := range ids {
		if strings.EqualFold(x, id) {
			return errors.New("пространство «" + name + "» ещё есть — его данные так не стираются")
		}
	}
	return nil
}
