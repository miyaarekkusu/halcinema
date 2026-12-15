package goodsorder

import "testing"

func TestNormalizeCategory(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"", "food", true}, // 未指定は旧クライアント互換で food
		{"food", "food", true},
		{"goods", "goods", true},
		{"FOOD", "", false},    // 大文字違いも許可外
		{" goods ", "", false}, // 前後空白付きも許可外
		{"drink", "", false},   // 許可外の値はエラー
		{"good", "", false},
		{"food,goods", "", false},
	}
	for _, c := range cases {
		got, ok := normalizeCategory(c.in)
		if got != c.want || ok != c.wantOK {
			t.Errorf("normalizeCategory(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.wantOK)
		}
	}
}
