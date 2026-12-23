package purge

import "testing"

func TestStrictPrompt(t *testing.T) {
	for _, tc := range []struct {
		body, cwd, want string
	}{
		{"Use {{cwd}} and {{cwd}}.", `C:\src`, "Use C:/src and C:/src.\n\nCurrent working directory: C:/src"},
		{"中文提示词", "/src", "中文提示词\n\nCurrent working directory: /src"},
		{"In {{cwd}} now\nPath: {{cwd}}\nEnd", "", "In now\nPath:\nEnd"},
		{"No directory", "", "No directory"},
	} {
		if got := strictPrompt(tc.body, tc.cwd); got != tc.want {
			t.Errorf("strictPrompt(%q, %q) = %q, want %q", tc.body, tc.cwd, got, tc.want)
		}
	}
}
