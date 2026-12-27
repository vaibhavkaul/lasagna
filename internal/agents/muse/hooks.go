package muse

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"golang.org/x/sys/unix"
)

const guardMatcher = `^(Bash|bash|Shell|shell|Edit|edit|edit_file|Write|write|write_file|ApplyPatch|apply_patch)$`
const guardInvocation = " hook native-repo-guard"

type guardHookGroup struct {
	Hooks   []guardHook `json:"hooks"`
	Matcher string      `json:"matcher"`
}

type guardHook struct {
	Command string `json:"command"`
	Type    string `json:"type"`
}

func configureRepoGuard(launch agents.LaunchContext) error {
	if launch.HookSocket == "" || launch.TrustedFolder == "" || launch.TrustedFolder != launch.Folder {
		return nil
	}
	if launch.WorkID == "" {
		return errors.New("work ID is required for the Muse repository guard")
	}
	work, err := unix.Open(launch.TrustedFolder, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(work)
	if err := unix.Mkdirat(work, ".muse", 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	project, err := unix.Openat(work, ".muse", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(project)

	var config map[string]json.RawMessage
	fd, err := unix.Openat(project, "hooks.json", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	switch {
	case err == nil:
		file := os.NewFile(uintptr(fd), "hooks.json")
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		const maxHookConfig = 1 << 20
		if !info.Mode().IsRegular() || info.Size() > maxHookConfig {
			return errors.New("invalid Muse hook configuration file")
		}
		data, err := io.ReadAll(io.LimitReader(file, maxHookConfig+1))
		if err != nil {
			return err
		}
		if len(data) > maxHookConfig {
			return errors.New("Muse hook configuration file is too large")
		}
		if err := json.Unmarshal(data, &config); err != nil {
			return err
		}
		if config == nil {
			return errors.New("Muse hook configuration must be a JSON object")
		}
	case errors.Is(err, unix.ENOENT):
		config = make(map[string]json.RawMessage)
	default:
		return err
	}

	var hooks map[string]json.RawMessage
	if raw, found := config["hooks"]; found {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return err
		}
		if hooks == nil {
			return errors.New("Muse hooks must be a JSON object")
		}
	} else {
		hooks = make(map[string]json.RawMessage)
	}
	var pre []json.RawMessage
	if raw, found := hooks["PreToolUse"]; found {
		if err := json.Unmarshal(raw, &pre); err != nil {
			return err
		}
		if pre == nil {
			return errors.New("Muse PreToolUse hooks must be a JSON array")
		}
	}
	// Muse's hook process strips the terminal environment. Pass the scoped
	// credentials as quoted arguments, so a daemon restart can update them.
	command := shell.Quote(launch.LasagnaExecutable) + guardInvocation + " " + shell.Quote(launch.WorkID) + " " + shell.Quote(launch.HookSocket)
	guard, err := json.Marshal(guardHookGroup{
		Hooks:   []guardHook{{Command: command, Type: "command"}},
		Matcher: guardMatcher,
	})
	if err != nil {
		return err
	}
	index := len(pre)
	for i, existing := range pre {
		var compact bytes.Buffer
		if json.Compact(&compact, existing) == nil && bytes.Equal(compact.Bytes(), guard) {
			return nil
		}
		var group guardHookGroup
		if json.Unmarshal(existing, &group) != nil || group.Matcher != guardMatcher || len(group.Hooks) != 1 || group.Hooks[0].Type != "command" {
			continue
		}
		oldCommand := group.Hooks[0].Command
		if strings.HasSuffix(oldCommand, guardInvocation) || strings.Contains(oldCommand, guardInvocation+" '") {
			// Preserve hand-edited groups that have additional fields.
			if encoded, err := json.Marshal(group); err == nil && bytes.Equal(compact.Bytes(), encoded) {
				index = i
				break
			}
		}
	}
	if index == len(pre) {
		pre = append(pre, guard)
	} else {
		pre[index] = guard
	}
	if hooks["PreToolUse"], err = json.Marshal(pre); err != nil {
		return err
	}
	if config["hooks"], err = json.Marshal(hooks); err != nil {
		return err
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	// Retain the directory descriptor while writing and atomically rename the
	// complete file. Neither the config nor a substituted symlink is opened for
	// writing, and rename replaces the directory entry itself.
	temporary := ".hooks-" + rand.Text() + ".tmp"
	fd, err = unix.Openat(project, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(project, temporary, 0)
	file := os.NewFile(uintptr(fd), temporary)
	_, err = file.Write(append(data, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write Muse hook configuration: %w", err)
	}
	return unix.Renameat(project, temporary, project, "hooks.json")
}
