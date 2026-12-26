package settings

import (
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

func TestPromptInTheFile(t *testing.T) {
	s := store(t)
	private.Folder(s.Folder)
	read := func(text string) (Settings, error) {
		t.Helper()
		if err := private.Write(s.File(), []byte(text)); err != nil {
			t.Fatal(err)
		}
		return s.Load()
	}
	for _, older := range []string{`{"version":3}`, `{"version":2}`} {
		if found, err := read(older); err != nil || found.Prompt != "" {
			t.Errorf("%q, %v", found.Prompt, err)
		}
	}
	// Somebody can have written it by hand. It goes to CloudReady as tidy as one that Outpost saved.
	for written, want := range map[string]string{
		`\r\nA GPU.\r\nUse it.\n`:              "A GPU.\nUse it.",
		` \n\t\r\n `:                           "",
		`\r\n \r\nA GPU.\r\n\r\n\tUse it.\r\n`: "A GPU.\n\n\tUse it.",
		`one\rtwo`:                             "one\ntwo",
		`  - a list\n`:                         "  - a list", // the blanks of a line stay
	} {
		if found, err := read(`{"version":3,"prompt":"` + written + `"}`); err != nil || found.Prompt != want {
			t.Errorf("%q became %q, %v", written, found.Prompt, err)
		}
	}
	// What can't be is wrong as all else is, and stays as it was written. The error is logged, so it doesn't have the text.
	for _, wrong := range []string{`"SECRET` + strings.Repeat("a", 4000) + `"`, `"SECRET\u001b"`, "\"SECRET\nx\"", `"SECRET \ud83d"`, `["SECRET"]`, `"SECRET`, `{"SECRET":"SECRET"}`} {
		text := `{"version":3,"prompt":` + wrong + `}`
		if found, err := read(text); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%.40s: %+v, %v", wrong, found.Prompt, err)
		}
		if _, err := s.Change(func(*Settings) error { return nil }); err == nil {
			t.Errorf("%.40s was overwritten", wrong)
		}
		if now, _ := os.ReadFile(s.File()); string(now) != text {
			t.Errorf("%.40s was changed", wrong)
		}
	}
}
