package update

import (
	"context"
	"fmt"
	"os/exec"
)

// signed says whether a program is signed and Apple notarized it. That asks Apple.
func signed(ctx context.Context, file string) error {
	ctx, done := context.WithTimeout(ctx, checking)
	defer done()
	said, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "--check-notarization", "-R=notarized", file).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %w. %s", ErrRefused, err, shortened(said))
	}
	return nil
}
