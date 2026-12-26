//go:build !darwin

package update

import "context"

// signed is only for a Mac.
func signed(context.Context, string) error { return nil }
