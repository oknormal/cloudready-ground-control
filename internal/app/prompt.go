package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
)

// prompt shows Outpost's part of what agents here are told first. The part of the person is changed in CloudReady.
func (a App) prompt(ctx context.Context, arguments []string) error {
	var edit bool
	var named string
	if _, err := a.flags("prompt", arguments, func(set *flag.FlagSet) {
		set.BoolVar(&edit, "edit", false, "Your part is changed in CloudReady, and no longer here")
		set.StringVar(&named, "product", "", "The product whose agents you want to read Outpost’s part for, by its name")
	}); err != nil {
		return err
	}
	if edit {
		return errors.New("your part is changed in CloudReady, and not here")
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	id, whose := "", "all products"
	if named != "" || len(now.Products) == 1 {
		p, err := productOf(now, named)
		if err != nil {
			return err
		}
		id, whose = p.ID, p.Name
	} else if len(now.Products) > 0 {
		id, whose = now.Products[0].ID, now.Products[0].Name
	}
	told, err := control.Told(ctx, control.Config{Store: a.Store, Runner: a.Runner, Repositories: a.Repositories, NoSandbox: noSandbox()}, now, id)
	if err != nil {
		told = fmt.Sprintf("It can’t be read: %v.", err)
	}
	fmt.Fprint(a.Out, "YOUR PART, for every agent here: you change it in CloudReady.\n\n")
	fmt.Fprintf(a.Out, "OUTPOST’S PART, for your agents of %s. Outpost writes it from your settings, so it can’t be edited.\n", whose)
	if named == "" && len(now.Products) > 1 {
		fmt.Fprintln(a.Out, "For another product, run: outpost prompt --product <name>")
	}
	fmt.Fprintf(a.Out, "\n%s\n", strings.TrimRight(told, "\n"))
	return nil
}
