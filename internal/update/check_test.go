package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// release is a fake of the releases on GitHub, with the files of version 0.7.0.
func release(t *testing.T, files map[string]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := files[strings.TrimPrefix(r.URL.Path, "/v0.7.0/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, text)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func good() map[string]string {
	files, sums := map[string]string{"attestations.jsonl": "{}"}, ""
	for _, one := range assets(true) {
		files[one.asset] = "the program " + one.asset
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(files[one.asset])), one.asset)
	}
	files["SHA256SUMS"] = sums
	return files
}

func empty(t *testing.T, folder string) {
	t.Helper()
	if left, err := os.ReadDir(folder); err != nil || len(left) > 0 {
		t.Errorf("there is %v, %v", left, err)
	}
}

func TestGet(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("nothing here has a signature of Apple")
	}
	asked := []string{}
	r := Release{Downloads: release(t, good()), Attested: func(_ context.Context, _, file, bundle, tag string) error {
		if _, err := os.Stat(bundle); err != nil {
			t.Error(err)
		}
		asked = append(asked, filepath.Base(file)+" "+tag)
		return nil
	}}
	folder := t.TempDir()
	sums, err := r.Get(t.Context(), "0.7.0", folder, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != len(assets(true)) || len(sums) != len(asked) || !strings.HasSuffix(asked[0], " v0.7.0") {
		t.Errorf("attestations of %v, sums %v", asked, sums)
	}
	if !there(Ready{Version: "0.7.0", Folder: folder, Sums: sums}) {
		t.Error("what it says isn't there")
	}
	os.WriteFile(filepath.Join(folder, name()), []byte("another"), 0o755)
	if there(Ready{Version: "0.7.0", Folder: folder, Sums: sums}) {
		t.Error("a program that was changed after the check counts")
	}
}

func TestGetRefuses(t *testing.T) {
	first := assets(true)[0].asset
	fine := func(context.Context, string, string, string, string) error { return nil }
	for name, one := range map[string]struct {
		change   func(map[string]string)
		attested func(context.Context, string, string, string, string) error
		refused  bool
	}{
		"wrong checksum":       {func(f map[string]string) { f[first] = "another program" }, fine, true},
		"no checksum":          {func(f map[string]string) { f["SHA256SUMS"] = "" }, fine, true},
		"two checksums":        {func(f map[string]string) { f["SHA256SUMS"] += f["SHA256SUMS"] }, fine, true},
		"no checksums at all":  {func(f map[string]string) { delete(f, "SHA256SUMS") }, fine, false},
		"no attestations":      {func(f map[string]string) { delete(f, "attestations.jsonl") }, fine, false},
		"program missing":      {func(f map[string]string) { delete(f, first) }, fine, false},
		"wrong attestation":    {func(map[string]string) {}, func(context.Context, string, string, string, string) error { return ErrRefused }, true},
		"it can't be verified": {func(map[string]string) {}, func(context.Context, string, string, string, string) error { return errors.New("no gh") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			files := good()
			one.change(files)
			folder := t.TempDir()
			sums, err := Release{Downloads: release(t, files), Attested: one.attested}.Get(t.Context(), "0.7.0", folder, true)
			if err == nil || sums != nil {
				t.Fatalf("it gave %v, %v", sums, err)
			}
			if errors.Is(err, ErrRefused) != one.refused {
				t.Errorf("refused is %v: %v", !one.refused, err)
			}
			empty(t, folder)
		})
	}
}

// TestAttested is with the real gh and a real release, so only with a network: OUTPOST_TEST_NETWORK=1.
func TestAttested(t *testing.T) {
	if os.Getenv("OUTPOST_TEST_NETWORK") == "" {
		t.Skip("OUTPOST_TEST_NETWORK isn't set")
	}
	came := t.TempDir()
	file, bundle := filepath.Join(came, "program"), filepath.Join(came, "attestations.jsonl")
	for asset, to := range map[string]string{assets(false)[0].asset: file, "attestations.jsonl": bundle} {
		if _, err := fetch(t.Context(), Downloads+"/v0.5.1/"+asset, to, largestProgram); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.1"); err != nil {
		t.Errorf("a real release: %v", err)
	}
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.0"); !errors.Is(err, ErrRefused) {
		t.Errorf("another tag: %v", err)
	}
	broken := filepath.Join(came, "none.jsonl")
	os.WriteFile(broken, nil, 0o600)
	if err := attestedByGh(t.Context(), folder, file, broken, "v0.5.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("no attestation: %v", err)
	}
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("x")
	f.Close()
	if err := attestedByGh(t.Context(), folder, file, bundle, "v0.5.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("a changed program: %v", err)
	}
}
