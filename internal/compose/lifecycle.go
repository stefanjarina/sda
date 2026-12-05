package compose

import (
	"errors"
	"io"
	"strconv"
)

// UpOptions are the knobs of Up.
type UpOptions struct {
	// NoStart runs `compose create` instead of `up` (containers stay stopped).
	NoStart bool
	// ForceRecreate recreates every container even if nothing changed.
	ForceRecreate bool
	// Wait waits for healthchecks / running state (`up --wait`).
	Wait bool
}

// Up runs `compose up --detach --remove-orphans [--wait] [--force-recreate]`
// or, with NoStart, `compose create --remove-orphans [--force-recreate]`.
// Stacks always run detached.
func (e *Engine) Up(p *Project, opts UpOptions) error {
	var args []string
	if opts.NoStart {
		args = []string{"create", "--remove-orphans"}
	} else {
		args = []string{"up", "--detach", "--remove-orphans"}
		if opts.Wait {
			args = append(args, "--wait")
		}
	}
	if opts.ForceRecreate {
		args = append(args, "--force-recreate")
	}
	return e.run(p.Env(), p.Args(args...)...)
}

// Start runs `compose start`: starts what exists, changes nothing.
func (e *Engine) Start(p *Project) error {
	return e.run(p.Env(), p.Args("start")...)
}

// Stop runs `compose stop`.
func (e *Engine) Stop(p *Project) error {
	return e.run(p.Env(), p.Args("stop")...)
}

// Restart runs `compose restart`.
func (e *Engine) Restart(p *Project) error {
	return e.run(p.Env(), p.Args("restart")...)
}

// Down runs `compose down --remove-orphans [--volumes]`. The shared network
// is external, so it is never removed.
func (e *Engine) Down(p *Project, volumes bool) error {
	args := []string{"down", "--remove-orphans"}
	if volumes {
		args = append(args, "--volumes")
	}
	return e.run(p.Env(), p.Args(args...)...)
}

// DownProject removes an orphaned project (its folder is gone) by name:
// Compose needs no files for `down`.
func (e *Engine) DownProject(project string, volumes bool) error {
	args := []string{"compose", "-p", project, "down", "--remove-orphans"}
	if volumes {
		args = append(args, "--volumes")
	}
	return e.run(nil, args...)
}

// Pull runs `compose pull --ignore-buildable`.
func (e *Engine) Pull(p *Project) error {
	return e.run(p.Env(), p.Args("pull", "--ignore-buildable")...)
}

// LogsOptions are the flags of `sda logs`.
type LogsOptions struct {
	// Member limits the output to one member; "" = all.
	Member     string
	Follow     bool
	Tail       int // < 0 = all lines
	Timestamps bool
}

// Logs streams `compose logs`. Logs are a raw stream even in JSON mode.
func (e *Engine) Logs(p *Project, opts LogsOptions) error {
	args := []string{"logs"}
	if opts.Follow {
		args = append(args, "--follow")
	}
	if opts.Tail >= 0 {
		args = append(args, "--tail", strconv.Itoa(opts.Tail))
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	if opts.Member != "" {
		args = append(args, opts.Member)
	}
	full := p.Args(args...)
	head := &headBuffer{limit: stderrHeadLimit}
	inv := Invocation{Args: full, Env: p.Env(), Stdout: e.Stdout, Stderr: io.MultiWriter(e.Stderr, head)}
	if err := e.exec(inv); err != nil {
		return classifyStreamedError(full, head.buf.String(), err)
	}
	return nil
}

// Exec runs `compose exec [-T] <member> <argv...>` with the terminal
// attached. tty=false adds -T (stdin or stdout is not a terminal). The
// error keeps the command's exit status (see ExitCode).
func (e *Engine) Exec(p *Project, member string, argv []string, tty bool) error {
	args := []string{"exec"}
	if !tty {
		args = append(args, "-T")
	}
	args = append(append(args, member), argv...)
	return e.runInteractive(p.Env(), p.Args(args...)...)
}

// EnsureNetwork creates the shared network when it does not exist and
// reports whether it did.
func (e *Engine) EnsureNetwork(name string) (bool, error) {
	if _, err := e.capture(nil, "network", "inspect", name); err == nil {
		return false, nil
	} else if errors.Is(err, ErrDaemonNotRunning) {
		return false, err
	}
	if _, err := e.capture(nil, "network", "create", name); err != nil {
		return false, err
	}
	return true, nil
}
