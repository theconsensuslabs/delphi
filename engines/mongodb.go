package engines

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var mongoEngine = engine{
	Unit: "docs",
	Open: func(s *session) error {
		port, err := freePort()
		if err != nil {
			return err
		}
		data := filepath.Join(s.Dir, "mongo")
		if err := os.MkdirAll(data, 0o755); err != nil {
			return err
		}
		log := filepath.Join(s.Dir, "mongod.log")
		if err := startServer(s, log, nil, mongoBin(s), "--dbpath", data, "--bind_ip", "127.0.0.1",
			"--port", strconv.Itoa(port), "--unixSocketPrefix", s.Dir, "--wiredTigerCacheSizeGB", "0.25"); err != nil {
			return err
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		if err := waitUntil(log, func() error {
			c, err := net.Dial("tcp", addr)
			if err == nil {
				c.Close()
			}
			return err
		}); err != nil {
			return err
		}
		return pythonDriver(s, "mongodb", "mongodb://"+addr)
	},
	Version: func(s *session) (string, error) {
		out, err := run("", mongoBin(s), "--version")
		line, _, _ := strings.Cut(out, "\n")
		return strings.TrimPrefix(line, "db version v"), err
	},
	Explain: func(s *session, q string) (plan, error) { return s.State.(*driver).explain(q, nil) },
}

func mongoBin(s *session) string { return findBin(s, "mongod", "mongodb/bin/mongod") }
