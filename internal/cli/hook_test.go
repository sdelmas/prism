package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateHookScript(t *testing.T) {
	script := generateHookScript("high", "text", 10)

	if !strings.Contains(script, hookMarkerStart) {
		t.Error("Script missing start marker")
	}
	if !strings.Contains(script, hookMarkerEnd) {
		t.Error("Script missing end marker")
	}
	if !strings.Contains(script, "prism review staged --fail-on high --format text --max-findings 10") {
		t.Error("Script missing prism command with correct flags")
	}
	if !strings.Contains(script, "PRISM_EXIT=$?") {
		t.Error("Script missing exit code capture")
	}
	if !strings.Contains(script, "exit 1") {
		t.Error("Script missing exit 1 for findings")
	}
	if !strings.Contains(script, "allowing commit") {
		t.Error("Script missing warning for errors")
	}
}

func TestGenerateHookScript_CustomFlags(t *testing.T) {
	script := generateHookScript("medium", "json", 5)

	if !strings.Contains(script, "--fail-on medium") {
		t.Error("Script doesn't use custom fail-on")
	}
	if !strings.Contains(script, "--format json") {
		t.Error("Script doesn't use custom format")
	}
	if !strings.Contains(script, "--max-findings 5") {
		t.Error("Script doesn't use custom max-findings")
	}
}

func TestReplacePrismSection_NoExisting(t *testing.T) {
	existing := "#!/bin/sh\nsome-other-hook\n"
	section := generateHookScript("high", "text", 10)

	result := replacePrismSection(existing, section)

	if !strings.HasPrefix(result, "#!/bin/sh\nsome-other-hook\n") {
		t.Error("Existing content should be preserved")
	}
	if !strings.Contains(result, hookMarkerStart) {
		t.Error("New section should be appended")
	}
	if !strings.Contains(result, "some-other-hook") {
		t.Error("Existing hook content should be preserved")
	}
}

func TestReplacePrismSection_ExistingSection(t *testing.T) {
	oldSection := generateHookScript("low", "text", 20)
	existing := "#!/bin/sh\nbefore\n" + oldSection + "after\n"
	newSection := generateHookScript("high", "json", 5)

	result := replacePrismSection(existing, newSection)

	if !strings.Contains(result, "before") {
		t.Error("Content before prism section should be preserved")
	}
	if !strings.Contains(result, "after") {
		t.Error("Content after prism section should be preserved")
	}
	if !strings.Contains(result, "--fail-on high") {
		t.Error("New section should have updated flags")
	}
	if strings.Contains(result, "--fail-on low") {
		t.Error("Old section should be replaced")
	}
}

func TestRemovePrismSection(t *testing.T) {
	section := generateHookScript("high", "text", 10)
	existing := "#!/bin/sh\nbefore\n" + section + "after\n"

	result := removePrismSection(existing)

	if strings.Contains(result, hookMarkerStart) {
		t.Error("Prism section should be removed")
	}
	if !strings.Contains(result, "before") {
		t.Error("Content before should be preserved")
	}
	if !strings.Contains(result, "after") {
		t.Error("Content after should be preserved")
	}
}

func TestRemovePrismSection_NoSection(t *testing.T) {
	existing := "#!/bin/sh\nsome-hook\n"
	result := removePrismSection(existing)
	if result != existing {
		t.Error("Content without prism section should be unchanged")
	}
}

func TestReplacePrismSection_NoTrailingNewline(t *testing.T) {
	existing := "#!/bin/sh\nsome-hook"
	section := generateHookScript("high", "text", 10)

	result := replacePrismSection(existing, section)

	if !strings.Contains(result, "some-hook") {
		t.Error("Existing content should be preserved")
	}
	if !strings.Contains(result, hookMarkerStart) {
		t.Error("Section should be appended")
	}
}

func TestHookInstallUninstall_ActivePath(t *testing.T) {
	tests := []struct {
		name      string
		hooksPath string // core.hooksPath; empty leaves it unset
		cwd       string
		want      string
	}{
		{"main worktree", "", "main", "main/.git/hooks/pre-commit"},
		{"linked worktree", "", "linked", "main/.git/hooks/pre-commit"},
		{"relative hooks path", ".githooks", "main", "main/.githooks/pre-commit"},
		{"relative hooks path, linked subdirectory", ".githooks", "linked/sub", "linked/.githooks/pre-commit"},
		{"leading space in hooks path", " hooks", "main", "main/ hooks/pre-commit"},
		{"absolute hooks path", "ABS/shared", "linked", "shared/pre-commit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// What `git -c core.hooksPath=…` and GIT_CONFIG_COUNT hand down.
			decoy := t.TempDir()
			t.Setenv("GIT_CONFIG_PARAMETERS", "'core.hooksPath'='"+decoy+"'")
			t.Setenv("GIT_CONFIG_COUNT", "1")
			t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
			t.Setenv("GIT_CONFIG_VALUE_0", decoy)

			isolateGit(t)

			root := t.TempDir()
			git := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", filepath.Join(root, "main")}, args...)...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			if err := os.Mkdir(filepath.Join(root, "main"), 0o755); err != nil {
				t.Fatal(err)
			}
			git("init", "-q")
			git("-c", "user.name=operator", "-c", "user.email=operator@example.test",
				"commit", "-q", "--allow-empty", "-m", "init")
			git("worktree", "add", "-q", "--detach", filepath.Join(root, "linked"))
			if err := os.Mkdir(filepath.Join(root, "linked", "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.hooksPath != "" {
				git("config", "core.hooksPath", strings.Replace(tt.hooksPath, "ABS", root, 1))
			}
			t.Chdir(filepath.Join(root, tt.cwd))

			if err := hookInstallCmd.RunE(hookInstallCmd, nil); err != nil || exitCode != ExitSuccess {
				t.Fatalf("install: err %v, exit code %d", err, exitCode)
			}
			want := filepath.Join(root, tt.want)
			content, err := os.ReadFile(want)
			if err != nil {
				t.Fatalf("hook not installed where git runs it: %v", err)
			}
			if !strings.Contains(string(content), hookMarkerStart) {
				t.Errorf("no prism section in %s", tt.want)
			}

			if err := hookUninstallCmd.RunE(hookUninstallCmd, nil); err != nil || exitCode != ExitSuccess {
				t.Fatalf("uninstall: err %v, exit code %d", err, exitCode)
			}
			if _, err := os.Stat(want); !os.IsNotExist(err) {
				t.Errorf("hook still present after uninstall: %v", err)
			}
		})
	}
}

// isolateGit clears inherited GIT_* settings, from a git hook or `git -c`:
// they would point the install at a real repository or a real shared hook.
func isolateGit(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "") // restores the value after the test
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	exitCode = ExitSuccess
	t.Cleanup(func() { exitCode = ExitSuccess })
}

func TestHookInstall_ExistingHookInterpreter(t *testing.T) {
	tests := []struct {
		name      string
		existing  string
		installed bool
	}{
		{"sh", "#!/bin/sh\ntrue\n", true},
		{"env bash", "#!/usr/bin/env bash\ntrue\n", true},
		{"env -S bash", "#!/usr/bin/env -S bash -e\ntrue\n", true},
		{"no interpreter line, git runs it in sh", "true\n", true},
		{"python", "#!/usr/bin/python3\nimport sys\nsys.exit(0)\n", false},
		{"env node", "#!/usr/bin/env node\nprocess.exit(0)\n", false},
		{"interpreter line alone", "#!\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateGit(t)
			root := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"config", "core.hooksPath", ".githooks"}} {
				cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			hook := filepath.Join(root, ".githooks", "pre-commit")
			if err := os.Mkdir(filepath.Dir(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hook, []byte(tt.existing), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)

			if err := hookInstallCmd.RunE(hookInstallCmd, nil); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(hook)
			if err != nil {
				t.Fatal(err)
			}
			if tt.installed {
				if exitCode != ExitSuccess || !strings.Contains(string(content), hookMarkerStart) {
					t.Errorf("not installed: exit code %d, hook:\n%s", exitCode, content)
				}
				return
			}
			if exitCode != ExitRuntimeError {
				t.Errorf("exit code = %d, want %d", exitCode, ExitRuntimeError)
			}
			if string(content) != tt.existing {
				t.Errorf("hook changed:\n%s", content)
			}
		})
	}
}

func TestReplacePrismSection_KeepsExistingStatus(t *testing.T) {
	section := generateHookScript("high", "text", 10)
	oldSection := hookMarkerStart + "\nprism review staged\n" + hookMarkerEnd + "\n"
	tests := []struct {
		name      string
		existing  string
		prismExit string
		want      int
	}{
		{"failing check, prism passes", "#!/bin/sh\n(exit 3)\n", "0", 3},
		{"failing check, prism errors", "#!/bin/sh\n(exit 3)\n", "2", 3},
		{"failing check, older prism section", "#!/bin/sh\n(exit 3)\n" + oldSection, "0", 3},
		{"failing check, prism finds", "#!/bin/sh\n(exit 3)\n", "1", 1},
		{"passing check, prism finds", "#!/bin/sh\ntrue\n", "1", 1},
		{"passing check, prism errors", "#!/bin/sh\ntrue\n", "2", 0},
		{"lines after the section decide", "#!/bin/sh\nfalse\n" + oldSection + "true\n", "0", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			stub := "#!/bin/sh\nexit " + tt.prismExit + "\n"
			if err := os.WriteFile(filepath.Join(dir, "prism"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			cmd := exec.Command("sh", "-c", replacePrismSection(tt.existing, section))
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil {
				t.Fatalf("hook did not run: %v", err)
			}
			if got := cmd.ProcessState.ExitCode(); got != tt.want {
				t.Errorf("hook exit = %d, want %d\n%s", got, tt.want, out)
			}
		})
	}
}
