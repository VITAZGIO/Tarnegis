// Package runkey — запись автозагрузки Windows (HKCU\...\Run), общая у
// прокси- и VPN-версии: одновременно работает одна копия программы, и
// автозапуск одной заменяет автозапуск другой.
//
// С ТЗ 74 (этап 3) запись зовётся Tarnegis, прежде — ssh_tunnel. Migrate
// переносит старую под новое имя: ту же команду и то же «выключено в
// Диспетчере задач», если его выключали.
package runkey

const (
	// Name — имя записи автозагрузки.
	Name = "Tarnegis"
	// OldName — имя до ТЗ 74.
	OldName = "ssh_tunnel"
)

// ExeOf — путь к программе из команды записи (в кавычках или без, с
// ключами или без).
func ExeOf(cmd string) string {
	cmd = trimSpace(cmd)
	if len(cmd) > 0 && cmd[0] == '"' {
		for i := 1; i < len(cmd); i++ {
			if cmd[i] == '"' {
				return cmd[1:i]
			}
		}
		return cmd[1:]
	}
	for i := 0; i < len(cmd); i++ {
		if cmd[i] == ' ' {
			return cmd[:i]
		}
	}
	return cmd
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
