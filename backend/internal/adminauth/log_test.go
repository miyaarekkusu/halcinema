package adminauth

import (
	"strings"
	"testing"
)

func TestBuildLog(t *testing.T) {
	row, err := buildLog(5, "gate.enter", "ticket:12", map[string]any{"from": 1, "to": 2})
	if err != nil {
		t.Fatal(err)
	}
	if row.AdminID != 5 || row.Action != "gate.enter" || row.Target == nil || *row.Target != "ticket:12" {
		t.Fatalf("row=%+v", row)
	}
	if row.Detail == nil || *row.Detail != `{"from":1,"to":2}` {
		t.Fatalf("detail=%v", row.Detail)
	}

	// target 空・detail nil は NULL
	row, err = buildLog(5, "login", "", nil)
	if err != nil || row.Target != nil || row.Detail != nil {
		t.Fatalf("row=%+v err=%v", row, err)
	}

	// string はそのまま
	row, _ = buildLog(5, "x", "", "plain text")
	if row.Detail == nil || *row.Detail != "plain text" {
		t.Fatalf("detail=%v", row.Detail)
	}

	// 型付き nil ポインタは NULL
	var p *struct{ A int }
	row, _ = buildLog(5, "x", "", p)
	if row.Detail != nil {
		t.Fatalf("typed nil detail=%v", *row.Detail)
	}
}

func TestBuildLogInvalid(t *testing.T) {
	cases := []struct {
		id     int64
		action string
		target string
		detail any
	}{
		{0, "login", "", nil},
		{1, "", "", nil},
		{1, strings.Repeat("a", 51), "", nil},
		{1, "x", strings.Repeat("t", 101), nil},
		{1, "x", "", make(chan int)}, // JSON にできない
	}
	for i, c := range cases {
		if _, err := buildLog(c.id, c.action, c.target, c.detail); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	if err := WriteLog(nil, 1, "login", "", nil); err == nil {
		t.Error("nil db accepted")
	}
}
