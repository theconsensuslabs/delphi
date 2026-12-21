package delphi

import "embed"

// PythonFiles holds the embedded Python helper scripts used by the Hyper,
// MongoDB, Elasticsearch, online, and z3 drivers.
//
//go:embed python/driver.py python/translate.py python/oracle.py
var PythonFiles embed.FS
