package mobile

import (
	"strings"

	"sshtunnel/internal/homelan"
)

// HomeRoutes — домашние сети других устройств, включённые на телефоне
// (ТЗ 68), через запятую: «192.168.1.0/24,…». Служба VPN заводит их в
// интерфейс поверх исключённых локальных сетей; куда вести каждый адрес
// (к роутеру или напрямую, если телефон дома), решает ядро. dir — папка
// данных приложения (настройки homelan.json).
func HomeRoutes(dir string) string {
	homelan.Ensure(dir)
	return strings.Join(homelan.UsedNets(), ",")
}
