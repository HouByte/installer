package install

import (
	"context"
	"errors"
	"os/exec"
)

// ExecFunc runs an external command and returns its exit code.
// A non-nil error means the command could not be executed at all.
type ExecFunc func(ctx context.Context, dir string, env []string, name string, args ...string) (int, error)

func defaultExec(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
	command := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		command.Dir = dir
	}
	if env != nil {
		command.Env = env
	}
	err := command.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (e *Engine) runTool(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
	if e.Exec != nil {
		return e.Exec(ctx, dir, env, name, args...)
	}
	return defaultExec(ctx, dir, env, name, args...)
}
