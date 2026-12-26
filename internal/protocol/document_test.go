package protocol

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"reflect"
	"regexp"
	"slices"
	"testing"
)

// Every message in PROTOCOL.md is one of the examples, so the document can't say something else than the code.
func TestTheDocumentHasTheExamples(t *testing.T) {
	document, err := os.ReadFile("../../PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	var sent, before, told []any
	example(t, "from-server.json", &sent)
	example(t, "from-server-5.json", &before)
	sent = append(sent, before...)
	example(t, "from-computer.json", &told)
	all := slices.Concat(sent, told)
	var setup map[string]map[string]any
	example(t, "setup.json", &setup)
	for _, one := range setup {
		for _, value := range one {
			all = append(all, value)
		}
	}

	shown := map[any]bool{} // with the side, because both have a "products"
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllSubmatch(document, -1) {
		var value map[string]any
		if err := json.Unmarshal(jsontext.Value(block[1]), &value); err != nil {
			t.Errorf("%v\n%s", err, block[1])
			continue
		}
		found := false
		for i, one := range all {
			if reflect.DeepEqual(one, any(value)) {
				found = true
				if i < len(sent) {
					shown[[2]any{"from CloudReady", value["type"]}] = true
				} else if kind, ok := value["type"]; ok {
					shown[[2]any{"from the computer", kind}] = true
				}
			}
		}
		if !found {
			t.Errorf("not in the examples:\n%s", block[1])
		}
	}
	for _, m := range []Message{Connected{}, Products{}, ChangePrompt{}, Called{}, Show{}, Start{}, Key{}, Name{}, Stop{}, Interrupt{}, Notify{}, End{}, Answer{}, Choose{},
		Hello{}, Agent{}, AskPerson{}, Answered{}, ProductsHere{}, Prompt{}, Kept{}, Usage{}, Leave{}, Needs{}, Withdraw{}, NewKey{}, Wake{}, Terminals{}, Migrate{}, Blocked{}, Ended{}, Alive{}} {
		side := "from the computer"
		if _, ok := m.(FromServer); ok {
			side = "from CloudReady"
		}
		if !shown[[2]any{side, m.kind()}] {
			t.Errorf("the document has no example of %q %s", m.kind(), side)
		}
	}
}
