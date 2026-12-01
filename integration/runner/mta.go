package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/d--j/go-milter/integration"
)

// ErrMTASkipped is returned by [MTA.Start] when the start command exited with [integration.ExitSkip]
// (e.g. because the MTA could not be installed)
var ErrMTASkipped = errors.New("MTA skipped")

type MTA struct {
	path       string
	Port       uint16
	cmd        *exec.Cmd
	dir        string
	tags       []string
	config     *Config
	wg         sync.WaitGroup
	once       sync.Once
	m          sync.Mutex
	failedTest bool
}

func NewMTA(path string, port uint16, config *Config) (*MTA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	tagsCmd := exec.CommandContext(ctx, "sh", path, "tags")
	out, err := tagsCmd.Output()
	cancel()
	if err != nil {
		return nil, fmt.Errorf("executing %s tags failed: %w", path, err)
	}
	tags := removeEmptyOrDuplicates(tagsSplit.Split(string(out), -1))
	if len(tags) == 0 {
		return nil, nil
	}
	return &MTA{
		path:   path,
		Port:   port,
		tags:   tags,
		config: config,
	}, nil
}

func (m *MTA) String() string {
	return fmt.Sprintf("%s (%s)", m.path, strings.Join(m.tags, ", "))
}

func (m *MTA) HasTag(tag string) bool {
	return slices.Contains(m.tags, tag)
}

func (m *MTA) MarkFailedTest() {
	m.m.Lock()
	defer m.m.Unlock()
	m.failedTest = true
}

func (m *MTA) Start() error {
	m.dir = path.Join(m.config.ScratchDir, fmt.Sprintf("mta-%d", m.Port))
	err := os.Mkdir(m.dir, 0755)
	if err != nil && !os.IsExist(err) {
		return err
	}
	m.cmd = exec.Command("sh", m.path, "start",
		"-mtaPort", fmt.Sprintf("%d", m.Port),
		"-receiverPort", fmt.Sprintf("%d", m.config.ReceiverPort),
		"-milterPort", fmt.Sprintf("%d", m.config.MilterPort),
		"-scratchDir", m.dir,
	)
	for _, t := range m.tags {
		if strings.HasPrefix(t, "sleep-") {
			d, err := time.ParseDuration(t[6:])
			if err != nil {
				return err
			}
			//goland:noinspection GoDeferInLoop
			defer func(d time.Duration) { time.Sleep(d) }(d)
			break
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	skipped := false
	m.wg.Go(func() {
		b, err := m.cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == integration.ExitSkip {
			m.m.Lock()
			skipped = true
			m.m.Unlock()
			LevelOneLogger.Printf("MTA %s skipped\n%s", m.path, b)
		}
		failed := !IsExpectedExitErr(err)
		if failed {
			LevelOneLogger.Print(err)
		}
		m.m.Lock()
		failedTest := m.failedTest
		m.m.Unlock()
		if failed || failedTest && len(b) > 0 {
			LevelOneLogger.Printf("MTA %s output\n%s", m.path, b)
		}
		cancel()
	})
	err = WaitForPort(ctx, m.Port)
	cancel()
	if err != nil {
		m.Stop()
		m.m.Lock()
		defer m.m.Unlock()
		if skipped {
			return ErrMTASkipped
		}
		return err
	}
	LevelOneLogger.Printf("MTA %s ready", m.path)
	return nil
}

func (m *MTA) Stop() {
	m.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		b, _ := exec.CommandContext(ctx, "sh", m.path, "stop",
			"-mtaPort", fmt.Sprintf("%d", m.Port),
			"-receiverPort", fmt.Sprintf("%d", m.config.ReceiverPort),
			"-milterPort", fmt.Sprintf("%d", m.config.MilterPort),
			"-scratchDir", m.dir,
		).CombinedOutput()
		cancel()
		if m.cmd != nil && m.cmd.Process != nil {
			_ = m.cmd.Process.Signal(syscall.SIGTERM)
			m.wg.Wait()
			m.cmd = nil
		}
		m.m.Lock()
		failedTest := m.failedTest
		m.m.Unlock()
		if failedTest && len(b) > 0 {
			LevelOneLogger.Printf("MTA %s stop output\n%s", m.path, b)
		}
	})
}
