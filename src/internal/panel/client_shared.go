package panel

// Учётные записи устройств в сети серверов (ТЗ 22): одна и та же запись
// (SSH-пользователь tun_*, его открытые ключи, заморозка, группы) есть на
// каждом сервере сети — устройство входит на любой из них тем же ключом.
// Закрытый ключ и пароль создателя по сети не ходят: закрытый остаётся на
// сервере, где запись заведена, пароль создателя — свой у каждого сервера.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// acctRec — учётная запись в общих данных сети.
type acctRec struct {
	Name    string     `json:"name"`
	Type    DeviceType `json:"type,omitempty"`
	Keys    []string   `json:"keys"`
	Off     bool       `json:"off,omitempty"`
	Groups  []string   `json:"groups,omitempty"`
	Origin  string     `json:"origin,omitempty"` // имя сервера, где заведена
	Created time.Time  `json:"created,omitempty"`
	// ТЗ 47: на каких серверах сети у записи есть вход (нет поля — на всех)
	// и выключена ли ей сеть устройств. Старые панели этих полей не знают.
	Servers []string `json:"servers,omitempty"`
	NoMesh  bool     `json:"noMesh,omitempty"`
}

// netOnlyAccounts — учётные записи сети серверов, которых на этом сервере
// нет (вход сюда им не разрешён, ТЗ 47): только имя пользователя, группы и
// «без сети устройств». Нужны meshd этого сервера, чтобы такое устройство
// было в своём пространстве и под своими клетками доступа. Без них сервер
// считал его устройством базовой сети, и для устройств, подключённых только
// к этому серверу, оно становилось чужим: «Связь с телефоном» и другие
// плагины своих устройств его не пускали.
func (n *ServerNet) netOnlyAccounts(local []Client) []Client {
	have := make(map[string]bool, len(local))
	for _, c := range local {
		have[c.Username] = true
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.f.Net == "" {
		return nil
	}
	var out []Client
	for k, it := range n.f.Items {
		user, ok := strings.CutPrefix(k, kAcct)
		if !ok || it.Del || user == "" || have[user] {
			continue
		}
		rec, ok := decodeItem[acctRec](it)
		if !ok {
			continue
		}
		groups, err := cleanGroups(rec.Groups)
		if err != nil {
			groups = nil
		}
		out = append(out, Client{Username: user, Groups: groups, NoMesh: rec.NoMesh})
	}
	slices.SortFunc(out, func(a, b Client) int { return strings.Compare(a.Username, b.Username) })
	return out
}

// knownUsers — хеш пользователя (userHash) → его имя: по нему узнаём владельца
// устройства в картине другого сервера. Учётные записи этого сервера и те
// записи сети серверов, которым вход сюда не разрешён: устройство такой записи
// на связи с другим сервером, но чьё оно — известно. Хеша здесь нет — владелец
// неизвестен. Сама берёт n.mu (netOnlyAccounts): звать до блокировки.
func (n *ServerNet) knownUsers() map[string]string {
	var local []Client
	if n.srv != nil {
		local = n.srv.clients.List()
	}
	users := map[string]string{}
	for _, c := range append(local, n.netOnlyAccounts(local)...) {
		users[userHash(c.Username)] = c.Username
	}
	return users
}

// recOfClient — запись для сети из клиента этого сервера.
func recOfClient(c Client, selfName string) acctRec {
	origin := c.Origin
	if origin == "" {
		origin = selfName
	}
	return acctRec{Name: c.Name, Type: c.DeviceType, Keys: c.keys(), Off: c.State == StateFrozen,
		Groups: append([]string(nil), c.Groups...), Origin: origin, Created: c.CreatedAt,
		Servers: slices.Clone(c.Servers), NoMesh: c.NoMesh}
}

// cleanServers — список серверов из сети: только похожие на id, без
// повторов, по порядку. nil остаётся nil («на всех»).
func cleanServers(in []string) []string {
	if in == nil {
		return nil
	}
	out := []string{}
	for _, id := range in {
		if !validServerID(id) || slices.Contains(out, id) {
			continue
		}
		out = append(out, id)
		if len(out) >= maxServers {
			break
		}
	}
	slices.Sort(out)
	return out
}

// cleanKeys — открытые ключи из сети: только разбираемые, без опций и
// комментариев, без повторов. В authorized_keys попадёт только такое.
func cleanKeys(in []string) []string {
	var out []string
	for _, k := range in {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k))
		if err != nil {
			continue
		}
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
		if !slices.Contains(out, line) {
			out = append(out, line)
		}
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// ApplyShared приводит учётную запись username к записи из сети: заводит,
// меняет ключи, замораживает, удаляет. Об этих изменениях сеть уже знает —
// onChange не зовётся.
func (m *ClientManager) ApplyShared(username string, rec *acctRec) error {
	if !ValidUsername(username) {
		return fmt.Errorf("неверное имя пользователя из сети: %q", username)
	}
	m.editMu.Lock()
	defer m.editMu.Unlock()
	c, exists := m.store.Get(ClientID(username))
	if rec == nil {
		if !exists {
			return nil
		}
		return m.deleteClient(c)
	}
	keys := cleanKeys(rec.Keys)
	if len(keys) == 0 {
		return errors.New("у учётной записи из сети нет годного ключа")
	}
	groups, err := cleanGroups(rec.Groups)
	if err != nil {
		groups = nil
	}
	name := strings.TrimSpace(rec.Name)
	if name == "" || len([]rune(name)) > maxNameLength {
		name = username
	}
	if !exists {
		return m.importClient(username, name, rec, keys, groups)
	}

	// Ключи: свой (у которого здесь есть закрытый) остаётся основным.
	next := c
	next.Name, next.Groups = name, groups
	next.Servers, next.NoMesh = cleanServers(rec.Servers), rec.NoMesh
	if validDeviceType(rec.Type) {
		next.DeviceType = rec.Type
	}
	if c.PrivateKey == "" || !slices.Contains(keys, c.PublicKey) {
		next.PublicKey, next.ExtraKeys = keys[0], keys[1:]
	} else {
		next.ExtraKeys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == c.PublicKey })
	}
	if len(next.ExtraKeys) == 0 {
		next.ExtraKeys = nil
	}
	keysChanged := !slices.Equal(c.keys(), next.keys())
	switch {
	case rec.Off && c.State != StateFrozen:
		if err := m.freeze(next); err != nil {
			return err
		}
		next.State = StateFrozen
	case !rec.Off && c.State == StateFrozen:
		next.State = StateActive
		content, err := m.provisioner.ReadAuthorizedKeys(username)
		if err != nil {
			return err
		}
		updated, err := withClientKeys(content, next)
		if err != nil {
			return err
		}
		if err := m.provisioner.WriteAuthorizedKeys(username, updated); err != nil {
			return err
		}
	case keysChanged && c.State != StateFrozen:
		content, err := m.provisioner.ReadAuthorizedKeys(username)
		if err != nil {
			return err
		}
		updated, err := withClientKeys(content, next)
		if err != nil {
			return err
		}
		if err := m.provisioner.WriteAuthorizedKeys(username, updated); err != nil {
			return err
		}
	}
	if sharedEqual(c, next) {
		return nil
	}
	return m.store.Put(next)
}

func sharedEqual(a, b Client) bool {
	return a.Name == b.Name && a.DeviceType == b.DeviceType && a.State == b.State &&
		a.PublicKey == b.PublicKey && slices.Equal(a.ExtraKeys, b.ExtraKeys) && slices.Equal(a.Groups, b.Groups) &&
		slices.Equal(a.Servers, b.Servers) && a.NoMesh == b.NoMesh
}

// importClient заводит пользователя, пришедшего из сети: те же имя и ключи,
// своего закрытого ключа нет.
func (m *ClientManager) importClient(username, name string, rec *acctRec, keys, groups []string) error {
	if err := m.provisioner.EnsureGroup(); err != nil {
		return fmt.Errorf("не могу подготовить группу %s: %w", sshdGroup, err)
	}
	c := Client{
		ID: ClientID(username), Name: name, DeviceType: rec.Type, CreatedAt: rec.Created,
		State: StateActive, Username: username, PublicKey: keys[0], ExtraKeys: keys[1:],
		Groups: groups, Origin: rec.Origin, Servers: cleanServers(rec.Servers), NoMesh: rec.NoMesh,
	}
	if !validDeviceType(c.DeviceType) {
		c.DeviceType = DeviceWindows
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	if len(c.ExtraKeys) == 0 {
		c.ExtraKeys = nil
	}
	first, err := AuthorizedKeysLine(keys[0], c.ID)
	if err != nil {
		return err
	}
	if err := m.provisioner.CreateUser(username, first); err != nil {
		return fmt.Errorf("не могу завести пользователя %s: %w", username, err)
	}
	if rec.Off {
		c.State = StateFrozen
		if err := m.provisioner.WriteAuthorizedKeys(username, ""); err != nil {
			_ = m.provisioner.DeleteUser(username)
			return err
		}
	} else if len(keys) > 1 {
		content, err := withClientKeys("", c)
		if err == nil {
			err = m.provisioner.WriteAuthorizedKeys(username, content)
		}
		if err != nil {
			_ = m.provisioner.DeleteUser(username)
			return err
		}
	}
	uid, err := m.provisioner.UID(username)
	if err != nil {
		_ = m.provisioner.DeleteUser(username)
		return fmt.Errorf("пользователь создан, но не удалось узнать его uid: %w", err)
	}
	c.UID = uid
	if err := m.store.Put(c); err != nil {
		_ = m.provisioner.DeleteUser(username)
		return err
	}
	if m.traffic != nil {
		if err := m.traffic.AddClient(c.ID, uid); err != nil {
			m.warn("не удалось завести правило учёта трафика для %s: %v", c.ID, err)
		}
	}
	return nil
}
