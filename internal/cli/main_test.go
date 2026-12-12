package cli

import (
	"os"
	"testing"
)

// runAsToolEnv makes the test binary claude-profile itself: a test that
// needs the real program in a child (the readline tests of tab completion)
// runs it through a link named claude-profile with this set.
const runAsToolEnv = "CLAUDE_PROFILE_TEST_RUN_AS_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(runAsToolEnv) == "1" {
		os.Exit(RunMultiCall(os.Args[0], os.Args[1:], OSDeps()))
	}
	os.Exit(m.Run())
}
