package engines

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Running clients and servers.

func run(stdin string, name string, args ...string) (string, error) {
	return runEnv(nil, stdin, name, args...)
}

// runEnv runs a command with extra environment settings and returns its
// standard output, or an error carrying its standard error.
func runEnv(env []string, stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = environ(env)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// runCombined returns standard output and standard error together, whatever
// the exit status, for clients that report on standard error.
func runCombined(stdin string, name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// stopProcess interrupts cmd, waits up to 30 seconds for it to exit, and kills
// it if it is still running.
func stopProcess(cmd *exec.Cmd) {
	cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		<-done
	}
}

// startServer starts a long-running process, logging to log, and stops it
// when the session closes.
func startServer(s *session, log string, env []string, name string, args ...string) error {
	f, err := os.Create(log)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, args...)
	cmd.Env = environ(env)
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		f.Close()
		return err
	}
	s.onInterrupt(func() {
		cmd.Process.Kill()
	})
	s.onClose(func() {
		stopProcess(cmd)
		f.Close()
	})
	return nil
}

// waitUntil polls ready until it succeeds, for a server starting up. The
// bound only catches a server that never comes up.
func waitUntil(log string, ready func() error) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err := ready()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			tail, _ := os.ReadFile(log)
			if len(tail) > 2000 {
				tail = tail[len(tail)-2000:]
			}
			return fmt.Errorf("server did not start: %w\n%s", err, tail)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// cacheDir holds engines delphi runs from a download rather than PATH.
func cacheDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "delphi")
}

// environ is this process's environment plus env, without AI_AGENT, which
// makes DuckDB 2.0 change its output format.
func environ(env []string) []string {
	return append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "AI_AGENT=") }), env...)
}

// findBin returns the variant's build when it names one, else the copy
// pinned under the cache directory, else name on PATH.
func findBin(s *session, name, cached string) string {
	if s.Bin != "" {
		return s.Bin
	}
	if cached != "" {
		if p := filepath.Join(cacheDir(), cached); exists(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// findBinDir is findBin for engines that need several programs from one
// directory: the variant names the directory.
func findBinDir(s *session, program, cached string) string {
	if s.Bin != "" {
		return s.Bin
	}
	if cached != "" && exists(filepath.Join(cacheDir(), cached, program)) {
		return filepath.Join(cacheDir(), cached)
	}
	if p, err := exec.LookPath(program); err == nil {
		return filepath.Dir(p)
	}
	return filepath.Join(cacheDir(), cached)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimRight(s, "\n"), "\n") {
		// Some clients end CSV lines with \r\n.
		if line = strings.TrimRight(line, " \r"); strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// A driver is a long-running helper process that reads the setup, then one
// query per line, and answers each with the plan followed by sections:
// @@RULES, @@ROWS, @@READ (the work, when counted), @@EMPTY (the engine
// proved the result empty), and @@END, or @@ERROR and @@END.
type driver struct {
	in  io.WriteCloser
	out *bufio.Reader
}

func startDriver(s *session, cmd *exec.Cmd) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	s.onInterrupt(func() {
		cmd.Process.Kill()
	})
	s.onClose(func() {
		in.Close()
		stopProcess(cmd)
	})
	s.State = &driver{in: in, out: bufio.NewReader(out)}
	_, err = io.WriteString(in, s.Setup+"\n@@QUERIES\n")
	return err
}

// explain sends one query; emptyLine reports whether a plan line shows an
// empty result, for a driver that does not say so itself.
func (d *driver) explain(query string, emptyLine func(string) bool) (plan, error) {
	if _, err := io.WriteString(d.in, strings.ReplaceAll(query, "\n", " ")+"\n"); err != nil {
		return plan{}, err
	}
	p := plan{EmptyKnown: true}
	section := "plan"
	for {
		line, err := d.out.ReadString('\n')
		if err != nil {
			return plan{}, fmt.Errorf("driver: %w", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "@@END":
			return p, nil
		case line == "@@EMPTY":
			p.Empty = true
		case line == "@@RULES" || line == "@@ROWS" || line == "@@READ":
			section = line
			p.HasRows = p.HasRows || line == "@@ROWS"
		case strings.HasPrefix(line, "@@ERROR "):
			for {
				if l, err := d.out.ReadString('\n'); err != nil || l == "@@END\n" {
					break
				}
			}
			return plan{}, errors.New(strings.TrimPrefix(line, "@@ERROR "))
		case section == "@@RULES":
			p.ChangedBy = dedupe(p.ChangedBy, line)
		case section == "@@ROWS":
			p.Rows = append(p.Rows, line)
		case section == "@@READ":
			if p.Work, err = strconv.ParseInt(line, 10, 64); err != nil {
				return plan{}, fmt.Errorf("driver: work %q: %w", line, err)
			}
			p.HasWork = true
		default:
			p.Lines = append(p.Lines, line)
			p.Empty = p.Empty || (emptyLine != nil && emptyLine(line))
		}
	}
}

// Hyper, MongoDB, Elasticsearch, online, and z3 run through python/driver.py,
// in the virtual environment that python/pyproject.toml describes. MongoDB and
// Elasticsearch run as servers in the session directory.

func pythonDriver(s *session, name, endpoint string) error {
	for _, f := range []string{"driver.py", "translate.py", "oracle.py"} {
		data, err := PythonFiles.ReadFile("python/" + f)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.Dir, f), data, 0o644); err != nil {
			return err
		}
	}
	script := filepath.Join(s.Dir, "driver.py")
	python := filepath.Join(cacheDir(), "venv", "bin", "python")
	return startDriver(s, exec.Command(python, "-I", script, name, endpoint, s.Dir))
}

func pythonPackageVersion(pkg string) func(s *session) (string, error) {
	return func(s *session) (string, error) {
		out, err := run("", filepath.Join(cacheDir(), "venv", "bin", "python"), "-I", "-c",
			"import importlib.metadata as m; print(m.version('"+pkg+"'))")
		return strings.TrimSpace(out), err
	}
}
