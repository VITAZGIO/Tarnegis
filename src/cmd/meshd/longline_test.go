package main

// Устройство с двумя десятками сетей Docker и т.п. шлёт длинные строки.
// Раньше meshd читал строки устройства в 4 КБ и на длинной молча рвал
// связь: устройство переподключалось по кругу, причины нигде не было.

import (
	"bufio"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestДлиннаяСтрокаОтУстройстваНеРвётСвязь(t *testing.T) {
	s, _ := testServer(t)
	addr := serve(t, s)
	w, _ := helloConn(t, addr, msg{Net: "k", Device: "big", Name: "b", Since: time.Now().Unix() - 5})

	// Неизвестная сервер операция с полем на 10 КБ: он должен её прочитать
	// и пропустить, а не закрыть соединение.
	long := strings.Repeat("x", 10<<10)
	if err := writeMsg(w.c, msg{Op: "что-то-новое", Error: long}); err != nil {
		t.Fatal(err)
	}
	if err := writeMsg(w.c, msg{Op: "ping", T: 42}); err != nil {
		t.Fatal(err)
	}
	if m := w.next(t, "pong"); m.T != 42 {
		t.Fatalf("pong: %+v", m)
	}
}

func TestПричинаРазрываПонятна(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, "соединение закрыто"},
		{io.EOF, "устройство закрыло соединение"},
		{bufio.ErrBufferFull, "строка от устройства длиннее 64 КБ"},
		{errors.New("что-то"), "что-то"},
	}
	for _, c := range cases {
		if got := readWhy(c.err, time.Minute); got != c.want {
			t.Fatalf("%v: %q", c.err, got)
		}
	}
	a, z := net.Pipe()
	defer z.Close()
	c := &ctrlConn{conn: a}
	c.closeWhy("первая")
	c.closeWhy("вторая")
	if c.reason() != "первая" {
		t.Fatalf("причина: %q", c.reason())
	}
}
