package traffic

// Week — для виджета телефона: всего за каждый из последних 7 дней (старые
// первыми, последний — сегодня) и сколько из сегодняшнего ушло по мобильной
// сети. ok == false — учёт не запущен (плагин выключен).
func Week() (days []int64, mobile int64, ok bool) {
	st := cur0()
	if st == nil {
		return nil, 0, false
	}
	for _, d := range build(st, "week", "all").Days {
		days = append(days, d.Server+d.Direct+d.Mesh)
	}
	t := build(st, "day", "mobile").Total
	return days, t.Server + t.Direct + t.Mesh, true
}
