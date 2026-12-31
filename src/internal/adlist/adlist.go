// Package adlist разбирает списки «Блокировки рекламы». Один разбор на всех:
// телефон и ПК (android/core.BlockList) и сервер сети (internal/node).
//
// Понимает формат hosts («0.0.0.0 имя»), одно имя в строке и простые правила
// adblock: «||имя^» — блокировать, «@@||имя^» — не блокировать. Всё, что нельзя
// выразить именем (звёздочки, регулярные выражения, пути, косметические
// правила), пропускается: лишняя блокировка хуже недостающей.
package adlist

import (
	"bufio"
	"io"
	"net"
	"strings"
)

// AllowPrefix — исключение в сохранённом списке: «@@имя».
const AllowPrefix = "@@"

// Parse читает список целиком. Исключения идут в том же порядке, с AllowPrefix.
func Parse(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, Line(sc.Text())...)
	}
	return out, sc.Err()
}

// Line — записи одной строки: обычно одна, в формате hosts бывает несколько.
func Line(line string) []string {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	// «!» и «[Adblock Plus]» — описание списка, а не имена.
	if line == "" || line[0] == '!' || line[0] == '[' || line[0] == '#' {
		return nil
	}
	if i := strings.IndexByte(line, '#'); i > 0 {
		// «имя # пояснение» — комментарий, а «сайт##.баннер» — косметическое
		// правило: оно прячет картинку, сайт целиком закрывать нельзя.
		if c := line[i-1]; c != ' ' && c != '\t' {
			return nil
		}
		line = line[:i]
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	if ip, _, _ := strings.Cut(f[0], "%"); net.ParseIP(ip) != nil {
		var out []string
		for _, x := range f[1:] {
			if n := Name(x); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	if len(f) != 1 {
		return nil
	}
	return rule(f[0])
}

func rule(s string) []string {
	s, allow := strings.CutPrefix(s, AllowPrefix)
	s = strings.TrimSuffix(s, "$important")
	if rest, ok := strings.CutPrefix(s, "||"); ok {
		s = strings.TrimSuffix(strings.TrimSuffix(rest, "|"), "^")
	}
	n := Name(s)
	if n == "" {
		return nil
	}
	if allow {
		n = AllowPrefix + n
	}
	return []string{n}
}

// Name приводит имя к виду списка; "" — это не имя.
//
// Имя без точки не годится никогда: блокировка действует и на поддомены, и
// запись «app» закрыла бы всю зону .app.
func Name(s string) string {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	s = strings.TrimPrefix(s, "*.")
	if len(s) > 253 || s == "localhost.localdomain" || net.ParseIP(s) != nil {
		return ""
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return ""
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return ""
		}
		for _, c := range l {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return ""
			}
		}
	}
	return s
}
