// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package l1host runs the OAI L1 (nr-softmodem in nFAPI PNF mode) as a
// child process of the O-DU. The DU and its local L1 are one operational
// bundle (docs/du-l1-bundle.md): starting the DU starts the L1, stopping the
// DU stops it, and an L1 exit is restarted by the DU under the configured
// delay and rate limit. Nothing here reads or interprets radio
// configuration; the L1 takes its own configuration document from the
// deployment.
package l1host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// Config is the local deployment policy for the owned L1 process. Every
// value is explicit; see config.LocalL1Config for the startup-document
// leaves that produce it.
type Config struct {
	// Executable is the absolute path of the L1 program.
	Executable string
	// Args is the complete argument vector after the program name.
	Args []string
	// WorkingDir is the process working directory (the OAI build resolves
	// its plug-ins relative to it).
	WorkingDir string
	// Environment is added to the O-DU's own environment for the child.
	Environment map[string]string
	// RestartDelay is the pause between an exit and the next launch.
	RestartDelay time.Duration
	// RestartLimit launches within RestartInterval put the supervisor into
	// the failed state: no further launch until the O-DU itself restarts.
	// Mirrors systemd's StartLimitBurst / StartLimitIntervalSec contract
	// that the separate L1 unit carried before the bundle.
	RestartLimit    int
	RestartInterval time.Duration
	// StopTimeout bounds the wait after SIGTERM before SIGKILL.
	StopTimeout time.Duration
	// LogLineMaxBytes bounds one captured output line; longer lines are
	// split at that size.
	LogLineMaxBytes int
}

// State is the supervisor's observable process state.
type State struct {
	// Running reports a live child process.
	Running bool
	PID     int
	// Starts counts launches since the supervisor started; Restarts is
	// Starts minus the first launch.
	Starts   int
	Restarts int
	// Failed is set when the restart limit was reached; the supervisor
	// launches nothing more.
	Failed bool
	// LastExit describes the most recent exit ("exit status 11",
	// "signal: killed"); empty until the first exit.
	LastExit   string
	LastExitAt time.Time
}

// Supervisor owns one L1 process at a time.
type Supervisor struct {
	cfg Config
	log logpkg.Logger

	mu       sync.Mutex
	state    State
	stopping bool
	cmd      *exec.Cmd
	launches []time.Time
	cancel   context.CancelFunc
	done     chan struct{}
}

// New validates the configuration against the host (the program, its
// working directory) and returns an unstarted supervisor.
func New(cfg Config, log logpkg.Logger) (*Supervisor, error) {
	if log == nil {
		return nil, errors.New("l1host: logger is required")
	}
	if !filepath.IsAbs(cfg.Executable) {
		return nil, fmt.Errorf("l1host: executable %q must be an absolute path", cfg.Executable)
	}
	st, err := os.Stat(cfg.Executable)
	if err != nil {
		return nil, fmt.Errorf("l1host: executable: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("l1host: executable %q is not an executable regular file", cfg.Executable)
	}
	if !filepath.IsAbs(cfg.WorkingDir) {
		return nil, fmt.Errorf("l1host: working_dir %q must be an absolute path", cfg.WorkingDir)
	}
	if st, err := os.Stat(cfg.WorkingDir); err != nil {
		return nil, fmt.Errorf("l1host: working_dir: %w", err)
	} else if !st.IsDir() {
		return nil, fmt.Errorf("l1host: working_dir %q is not a directory", cfg.WorkingDir)
	}
	if cfg.RestartDelay <= 0 || cfg.RestartLimit <= 0 || cfg.RestartInterval <= 0 || cfg.StopTimeout <= 0 || cfg.LogLineMaxBytes <= 0 {
		return nil, errors.New("l1host: restart_delay, restart_limit, restart_interval, stop_timeout and log_line_max_bytes must all be positive")
	}
	for k := range cfg.Environment {
		if k == "" || strings.Contains(k, "=") {
			return nil, fmt.Errorf("l1host: environment key %q is not a variable name", k)
		}
	}
	return &Supervisor{cfg: cfg, log: log, done: make(chan struct{})}, nil
}

// Start launches the L1 and supervises it until Stop or the restart
// limit. The first launch failing to start is returned; later exits are
// handled by the restart policy.
func (s *Supervisor) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	cmd, wait, err := s.launch(ctx)
	if err != nil {
		cancel()
		close(s.done)
		return err
	}
	go s.loop(ctx, cmd, wait)
	return nil
}

// Stop terminates the L1 (SIGTERM, then SIGKILL after StopTimeout) and
// returns once the supervisor loop has ended. Safe to call once.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		<-s.done
		return
	}
	s.stopping = true
	cancel, cmd := s.cancel, s.cmd
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		terminate(cmd.Process)
	}
	select {
	case <-s.done:
	case <-time.After(s.cfg.StopTimeout):
		s.mu.Lock()
		cmd = s.cmd
		s.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			s.log.Warnf("[l1] process pid=%d did not exit within %s of SIGTERM; killing", cmd.Process.Pid, s.cfg.StopTimeout)
			kill(cmd.Process)
		}
		<-s.done
	}
}

// State returns a snapshot of the process state.
func (s *Supervisor) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// launch starts one instance and returns it with a wait function that
// completes when the process has exited and its output is drained.
func (s *Supervisor) launch(ctx context.Context) (*exec.Cmd, func() error, error) {
	cmd := exec.Command(s.cfg.Executable, s.cfg.Args...)
	cmd.Dir = s.cfg.WorkingDir
	env := os.Environ()
	for k, v := range s.cfg.Environment {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	cmd.Stdin = nil
	setProcessGroup(cmd)
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("l1host: output pipe: %w", err)
	}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, nil, fmt.Errorf("l1host: start %s: %w", s.cfg.Executable, err)
	}
	_ = w.Close()
	s.mu.Lock()
	s.cmd = cmd
	s.state.Running = true
	s.state.PID = cmd.Process.Pid
	s.state.Starts++
	if s.state.Starts > 1 {
		s.state.Restarts = s.state.Starts - 1
	}
	s.launches = append(s.launches, time.Now())
	starts := s.state.Starts
	s.mu.Unlock()
	s.log.Infof("[l1] process started pid=%d launch=%d exec=%s args=%q dir=%s", cmd.Process.Pid, starts, s.cfg.Executable, s.cfg.Args, s.cfg.WorkingDir)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		s.relay(r)
		_ = r.Close()
	}()
	wait := func() error {
		err := cmd.Wait()
		<-drained
		return err
	}
	_ = ctx
	return cmd, wait, nil
}

// loop applies the restart policy until Stop or the limit.
func (s *Supervisor) loop(ctx context.Context, cmd *exec.Cmd, wait func() error) {
	defer close(s.done)
	for {
		err := wait()
		exit := exitDescription(cmd, err)
		s.mu.Lock()
		s.state.Running = false
		s.state.PID = 0
		s.state.LastExit = exit
		s.state.LastExitAt = time.Now()
		s.cmd = nil
		stopping := s.stopping
		s.mu.Unlock()
		if stopping || ctx.Err() != nil {
			s.log.Infof("[l1] process exited during stop: %s", exit)
			return
		}
		if s.limitReached() {
			s.mu.Lock()
			s.state.Failed = true
			restarts := s.state.Restarts
			s.mu.Unlock()
			s.log.Errorf("[l1] process exited (%s); restart limit %d within %s reached after %d restarts; not launching again until the O-DU restarts", exit, s.cfg.RestartLimit, s.cfg.RestartInterval, restarts)
			return
		}
		s.log.Warnf("[l1] process exited (%s); relaunching in %s", exit, s.cfg.RestartDelay)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.cfg.RestartDelay):
		}
		next, nextWait, err := s.launch(ctx)
		if err != nil {
			s.mu.Lock()
			s.state.Failed = true
			s.state.LastExit = err.Error()
			s.state.LastExitAt = time.Now()
			s.mu.Unlock()
			s.log.Errorf("[l1] relaunch failed: %v", err)
			return
		}
		cmd, wait = next, nextWait
	}
}

// limitReached reports whether RestartLimit launches fall inside the
// trailing RestartInterval, counting the launch that would come next.
func (s *Supervisor) limitReached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-s.cfg.RestartInterval)
	kept := s.launches[:0]
	for _, t := range s.launches {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.launches = kept
	return len(s.launches) >= s.cfg.RestartLimit
}

var ansiCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// relay forwards each output line of the L1 into the O-DU log. OAI colours
// its output with ANSI sequences; those are removed so the line is plain
// text for the log stores and the dashboard.
func (s *Supervisor) relay(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, s.cfg.LogLineMaxBytes), s.cfg.LogLineMaxBytes)
	for sc.Scan() {
		line := strings.TrimRight(ansiCSI.ReplaceAllString(sc.Text(), ""), " \t\r")
		if line == "" {
			continue
		}
		s.log.Infof("[l1] %s", line)
	}
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
		if errors.Is(err, bufio.ErrTooLong) {
			s.log.Warnf("[l1] output line longer than %d bytes; remaining output of this instance is not relayed", s.cfg.LogLineMaxBytes)
			_, _ = io.Copy(io.Discard, r)
			return
		}
		s.log.Warnf("[l1] output relay ended: %v", err)
	}
}

func exitDescription(cmd *exec.Cmd, err error) string {
	if err == nil {
		return "exit status 0"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.String()
	}
	return err.Error()
}
