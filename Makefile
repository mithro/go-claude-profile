# claude-profile and claude-chrome developer tasks.
#
# Tests keep their temporary files under ./_tmp, never the RAM-backed /tmp.
# The leading _ makes go ignore it, so ./... never picks up another go
# process's temporary packages there.

GO ?= go
export TMPDIR := $(CURDIR)/_tmp
export GOTMPDIR := $(CURDIR)/_tmp

.PHONY: test test-live test-chrome-live test-migrate-live vet fmt-check build

test: | _tmp
	$(GO) test -race ./...

# Starts real systemd user scopes (needs a running user manager).
test-live: | _tmp
	$(GO) test -race -tags systemdlive -count=1 ./internal/launch/

# Runs real Chromes on private displays (from :70 up) with a private session
# bus; needs Xvfb, Xephyr, xdotool, xclip, xdg-dbus-proxy, xdg-desktop-portal(-gtk),
# google-chrome and a systemd user manager. See internal/chromecli/live_test.go.
test-chrome-live: | _tmp
	# -p 1: both packages start an Xvfb from :70 up, so they must not race for it.
	$(GO) test -race -tags chromelive -count=1 -p 1 -v ./internal/x11/ ./internal/chromecli/

# Migrates a throwaway session between two of your real, logged-in profiles
# and resumes it in the real Claude Code on each side (four small requests):
#   make test-migrate-live MIGRATE_LIVE_FROM=default MIGRATE_LIVE_TO=other
# See internal/cli/live_migrate_test.go.
test-migrate-live: | _tmp
	$(GO) test -race -tags claudelive -count=1 -v -run TestLiveMigrateResume ./internal/cli/

vet:
	$(GO) vet ./...

fmt-check:
	test -z "$$(gofmt -l .)"

build: | _tmp
	$(GO) build -o claude-profile ./cmd/claude-profile
	$(GO) build -o claude-chrome ./cmd/claude-chrome

_tmp:
	mkdir -p _tmp
