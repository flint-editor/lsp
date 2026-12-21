package main

// A language server's log, for the Language Servers page (feature lsp-processes): the server's
// error output goes to STATE/logs/PROGRAM-LANG-HASH.log (HASH names the project, so windows on other
// projects keep their own), emptied when the server starts, with its window/logMessage and
// window/showMessage messages among it. The server appends, so a log that passes serverLogMax is
// emptied in place and carries on. The page names the file and its process (servers_page.go).

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	featureLspProcesses = "lsp-processes"
	serverLogMax        = 16 << 20
	serverLogCheck      = 30 * time.Second
)

// serverLogPath is where a language's server of that program logs for the project
func serverLogPath(state, project, program, lang string) string {
	h := fnv.New32a()
	h.Write([]byte(project))
	name := fmt.Sprintf("%s-%s-%08x.log", idWord(baseName(program)), strings.ToLower(idWord(lang)), h.Sum32())
	return filepath.Join(state, "logs", name)
}

// openLog empties the server's log and returns it open for appending, the server's error output;
// nil (the extension's own error output then) when there is no state folder or it cannot be made
func (s *server) openLog(program string) *os.File {
	if s.l.state == "" {
		return nil
	}
	path := serverLogPath(s.l.state, s.l.project, program, s.lang)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	s.logMu.Lock()
	if s.logFile != nil {
		s.logFile.Close()
	}
	s.logPath, s.logFile = path, f
	s.logMu.Unlock()
	go s.trimLog(path)
	return f
}

// logLine appends a line of the extension's to the server's log
func (s *server) logLine(text string) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if s.logFile != nil {
		s.logFile.WriteString(strings.TrimRight(text, "\n") + "\n")
	}
}

// closeLog closes the extension's handle once the server is gone (the file stays for the page)
func (s *server) closeLog() {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if s.logFile != nil {
		s.logFile.Close()
		s.logFile = nil
	}
}

// logName is the server's log, or "" before it started
func (s *server) logName() string {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return s.logPath
}

// trimLog empties the log in place whenever it passes serverLogMax, until the server ends
func (s *server) trimLog(path string) {
	tick := time.NewTicker(serverLogCheck)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
			if info, err := os.Stat(path); err == nil && info.Size() > serverLogMax {
				os.Truncate(path, 0)
				s.logLine("(the log passed 16 MiB and was emptied)")
			}
		}
	}
}

// logLevel is a window/logMessage type's word
func logLevel(t int) string {
	switch t {
	case 1:
		return "Error"
	case 2:
		return "Warning"
	case 3:
		return "Info"
	case 4:
		return "Log"
	}
	return "Debug"
}
