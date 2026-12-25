package cli

import (
	"errors"

	"github.com/mithro/go-claude-profile/internal/monitor"
)

// monitorServe is monitor --serve.
func monitorServe(d Deps, w *world, read func(noTranscripts bool) monitor.Snapshot, statePath, listen string, noOpen bool) int {
	return fail(d, errors.New("monitor --serve is not built yet"))
}
