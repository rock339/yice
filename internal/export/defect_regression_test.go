package export

import "testing"

func TestCSVSafeEscapesFormulaWithLeadingWhitespace(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"=SUM(A1)", "'=SUM(A1)"},
		{" =cmd|' /C calc'!A0", "' =cmd|' /C calc'!A0"},
		{"\t=1+1", "'\t=1+1"},
		{"\r@cmd", "'\r@cmd"},
		{"\n+1", "'\n+1"},
		{"  -2", "'  -2"},
		{"\u3000=危险", "'\u3000=危险"},
		{"普通文本", "普通文本"},
		{" 普通 文本", " 普通 文本"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := csvSafe(tc.in); got != tc.want {
			t.Fatalf("csvSafe(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}
