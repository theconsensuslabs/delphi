package engines

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

var elasticEngine = engine{
	Unit: "docs",
	Open: func(s *session) error {
		port, err := freePort()
		if err != nil {
			return err
		}
		transport, err := freePort()
		if err != nil {
			return err
		}
		log := filepath.Join(s.Dir, "elasticsearch.log")
		if err := startServer(s, log, []string{"ES_JAVA_OPTS=-Xms512m -Xmx512m"}, elasticBin(s),
			"-E", "discovery.type=single-node", "-E", "xpack.security.enabled=false", "-E", "xpack.ml.enabled=false",
			"-E", "ingest.geoip.downloader.enabled=false", "-E", "http.host=127.0.0.1", "-E", "http.port="+strconv.Itoa(port),
			"-E", "transport.port="+strconv.Itoa(transport), "-E", "path.data="+filepath.Join(s.Dir, "es-data"),
			"-E", "path.logs="+filepath.Join(s.Dir, "es-logs"), "-E", "cluster.name=delphi"); err != nil {
			return err
		}
		url := fmt.Sprintf("http://127.0.0.1:%d", port)
		if err := waitUntil(log, func() error {
			r, err := http.Get(url + "/_cluster/health?wait_for_status=yellow&timeout=1s")
			if err != nil {
				return err
			}
			r.Body.Close()
			if r.StatusCode != 200 {
				return fmt.Errorf("status %d", r.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return pythonDriver(s, "elasticsearch", url)
	},
	Version: func(s *session) (string, error) {
		out, err := runEnv([]string{"ES_JAVA_OPTS=-Xms64m -Xmx64m"}, "", elasticBin(s), "--version")
		f := strings.Fields(strings.ReplaceAll(out, ",", " "))
		for i, w := range f {
			if w == "Version:" && i+1 < len(f) {
				return f[i+1], err
			}
		}
		return strings.TrimSpace(out), err
	},
	Explain: func(s *session, q string) (plan, error) { return s.State.(*driver).explain(q, nil) },
}

func elasticBin(s *session) string {
	return findBin(s, "elasticsearch", "elasticsearch/bin/elasticsearch")
}
