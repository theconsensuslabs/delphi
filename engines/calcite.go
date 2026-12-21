package engines

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Calcite is a library, so a small Java driver (calcite/) plans and runs each
// query in one long-running process with in-memory tables. It has no storage
// of its own, so it reports no work.

var calciteEngine = engine{
	Unit:    "rows",
	Open:    calciteOpen,
	Version: calciteVersion,
	Explain: calciteExplain,
}

// calciteHome holds calcite-classes, the compiled driver, and calcite-lib,
// Calcite's jars; calcite/build.sh fills both.
func calciteHome(s *session) string {
	if s.Bin != "" {
		return s.Bin
	}
	return cacheDir()
}

func calciteOpen(s *session) error {
	home := calciteHome(s)
	classes := filepath.Join(home, "calcite-classes")
	if _, err := os.Stat(filepath.Join(classes, "delphi", "Driver.class")); err != nil {
		return errors.New("calcite driver not built: run calcite/build.sh")
	}
	return startDriver(s, exec.Command("java", "-cp", classes+string(os.PathListSeparator)+filepath.Join(home, "calcite-lib", "*"), "delphi.Driver"))
}

func calciteVersion(s *session) (string, error) {
	jars, _ := filepath.Glob(filepath.Join(calciteHome(s), "calcite-lib", "calcite-core-*.jar"))
	if len(jars) == 0 {
		return "", errors.New("no calcite-core jar")
	}
	return strings.TrimSuffix(strings.TrimPrefix(filepath.Base(jars[0]), "calcite-core-"), ".jar"), nil
}

func calciteExplain(s *session, query string) (plan, error) {
	return s.State.(*driver).explain(query, func(line string) bool { return strings.HasSuffix(line, "Values; rows: 0") })
}
