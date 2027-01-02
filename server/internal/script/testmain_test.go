package script

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if handled, code := MaybeRunChild(os.Args, os.Stdin, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}
