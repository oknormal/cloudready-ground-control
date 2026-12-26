package view

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

func TestUpdates(t *testing.T) {
	s := state()
	if Of(s).Settings.Update != nil {
		t.Error("something is said before anything is known")
	}
	const why = "This Outpost was built from its source, so it doesn’t update itself."
	for _, one := range []struct {
		is            update.State
		text          string
		late, offered bool
	}{
		{update.State{Kind: update.Current}, "Outpost looks once a day for a newer one", false, false},
		{update.State{Kind: update.Current, Looked: true}, "Up to date", false, false},
		{update.State{Kind: update.Soon, Latest: "0.7.0"}, "Out of date. Version 0.7.0 is installed soon, while no agent works", true, true},
		{update.State{Kind: update.Waiting, Latest: "0.7.0", Days: 1}, "Out of date for 1 day. Version 0.7.0 is installed when no agent works", true, true},
		{update.State{Kind: update.Off, Latest: "0.7.0", Days: 4}, "Out of date for 4 days. Version 0.7.0 is there.", true, true},
		{update.State{Kind: update.Failed, Latest: "0.7.0", Why: "It failed."}, "Out of date. It failed.", true, true},
		{update.State{Kind: update.Cannot, Latest: "0.7.0", Why: "It can’t."}, "Out of date. Version 0.7.0 is there. It can’t.", true, false},
		{update.State{Kind: update.Cannot, Why: why}, why, false, false},
	} {
		s.Update = one.is
		u := Of(s).Settings.Update
		if u.Text != one.text || u.Late != one.late || u.Offered != one.offered || (u.Itself == nil) != (one.is.Kind == update.Cannot) {
			t.Errorf("%+v: %+v", one.is, u)
		}
	}
	s.Update = update.State{Kind: update.Current}
	for _, value := range []string{settings.On, settings.Off} {
		if err := change(&s.Settings, theUpdates, value); err != nil || Of(s).Settings.Update.Itself.Value != value {
			t.Errorf("%s: %v", value, err)
		}
	}
}
