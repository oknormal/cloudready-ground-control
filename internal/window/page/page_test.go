package page_test

import (
	_ "embed"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

//go:embed page.html
var source string

// The names in the page are of other people. Nothing in it could make more than text of them, and nothing in it loads or keeps anything.
func TestPageOnlyShowsText(t *testing.T) {
	for _, never := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser", "createContextualFragment", "srcdoc", "eval(", "Function(",
		"fetch(", "XMLHttpRequest", "WebSocket", "EventSource", "import(", "Worker", "localStorage", "sessionStorage", "indexedDB", "document.cookie", "location", "open(",
		"<a ", "'a'", "<iframe", "<img", "<link", "javascript:", ".href", "@import", "onclick="} {
		text := strings.ReplaceAll(source, "    open(o) {", "") // what the program calls
		if strings.Contains(text, never) {
			t.Errorf("the page has %q", never)
		}
	}
	for _, address := range regexp.MustCompile(`(?:https?:)?//[a-z][^\s'"]*\.[^\s'"]*`).FindAllString(source, -1) {
		if address != "http://www.w3.org/2000/svg" {
			t.Errorf("the page has the address %s", address)
		}
	}
	html := page.HTML(false)
	if all := page.HTML(true); strings.Contains(all, "{class}") || strings.Replace(all, `class="apart"`, `class=""`, 1) != html {
		t.Error("the page of the settings is another one")
	}
	policy := regexp.MustCompile(`content="([^"]*)"`).FindStringSubmatch(html)[1]
	if !regexp.MustCompile(`^default-src 'none'; script-src 'sha256-[\w+/]{43}='; style-src 'sha256-[\w+/]{43}='; font-src data:; base-uri 'none'; form-action 'none'$`).MatchString(policy) {
		t.Error(policy)
	}
	if strings.Count(html, "<script") != 1 || strings.Count(html, "<style") != 1 || strings.Contains(html, "{font}") {
		t.Error("the page isn't complete, or has more than one script and one style")
	}
}

// The page and the program name the same things.
func TestPageKnowsAll(t *testing.T) {
	var did []string
	for _, one := range regexp.MustCompile(`\bact\('([a-z-]+)'`).FindAllStringSubmatch(source, -1) {
		did = append(did, one[1])
	}
	did = append(did, string(window.TryAgain), string(window.LogIn), string(window.FinishMove)) // come with their button
	all := []window.Do{window.OpenSite, window.OpenSettings, window.OpenChat, window.OpenPage, window.Stop, window.StopAll, window.Migrate, window.TryAgain, window.LogIn, window.LogOut,
		window.Quit, window.Answer, window.ChooseFolder, window.Set, window.SetFor, window.AsOthers, window.Limit, window.Rename, window.AddSite, window.AskProducts, window.UndoMove, window.FinishMove, window.Restarts, window.Seen,
		window.ReadPrompt, window.KeepPrompt, window.SavePrompt}
	for _, do := range all {
		if !slices.Contains(did, string(do)) {
			t.Errorf("the page never asks for %q", do)
		}
	}
	for _, do := range did {
		if !slices.Contains(all, window.Do(do)) {
			t.Errorf("the program doesn't know %q", do)
		}
	}

	seen := map[reflect.Type]bool{}
	var fields func(reflect.Type)
	fields = func(of reflect.Type) {
		for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice {
			of = of.Elem()
		}
		if of.Kind() != reflect.Struct || seen[of] {
			return
		}
		seen[of] = true
		for i := range of.NumField() {
			name, _, _ := strings.Cut(of.Field(i).Tag.Get("json"), ",")
			if !regexp.MustCompile(`\.` + name + `\b`).MatchString(source) {
				t.Errorf("the page doesn't show %s.%s", of.Name(), of.Field(i).Name)
			}
			fields(of.Field(i).Type)
		}
	}
	fields(reflect.TypeFor[window.State]())
}
