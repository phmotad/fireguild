package gitevents

import (
	"os"

	"github.com/phmotad/fireguild/internal/egress"
)

// The tests talk to servers on this machine, which the hub refuses by
// default (package egress).
func init() { os.Setenv(egress.Env, "127.0.0.0/8,::1,localhost") }
