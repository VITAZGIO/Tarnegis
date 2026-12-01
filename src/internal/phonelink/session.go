package phonelink

import "strings"

// В какой сеанс Windows вставлять (ТЗ 60). Телефон при подключении по RDP
// называет себя меткой (имя клиента RDP, у каждой записи своя), Windows
// хранит это имя у сеанса. Сеанс с этой меткой, активный и открытый по RDP, —
// это и есть тот, что на экране телефона, сколько бы сеансов ни было открыто.
// Нет такого или их два — не вставляем.

// winSession — сеанс Windows.
type winSession struct {
	ID     uint32
	Active bool
	RDP    bool
	Client string // имя клиента RDP
}

// chooseSession — сеанс с меткой tag. Без метки (фото из «Связи с телефоном»
// и со старого телефона) — единственный активный.
func chooseSession(list []winSession, tag string) (uint32, error) {
	var found []winSession
	for _, s := range list {
		if s.Active && (tag == "" || s.RDP && strings.EqualFold(s.Client, tag)) {
			found = append(found, s)
		}
	}
	switch {
	case len(found) == 1:
		return found[0].ID, nil
	case len(found) > 1:
		return 0, &fileErr{Code: "many", Text: "на компьютере открыто несколько сеансов — непонятно, в какой вставить"}
	case tag != "":
		return 0, &fileErr{Code: "other", Text: "этот сеанс удалённого стола открыт не на выбранном компьютере"}
	}
	return 0, &fileErr{Code: "nouser", Text: "на компьютере никто не вошёл в Windows"}
}
