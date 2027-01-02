package calibration

import (
	"os"
	"testing"

	"ai-subscriptions/internal/script"
)

func TestMain(m *testing.M) {
	if handled, code := script.MaybeRunChild(os.Args, os.Stdin, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}
