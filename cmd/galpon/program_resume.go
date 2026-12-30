package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"
)

// A terminal that can resume programs after it restarts gives its first
// process this token (Program Resume Protocol, OSC 7577:
// https://www.superlogical.com/rex/docs/build/program-resume).
const programResumeTokenVariable = "OSC7577_TOKEN"

// maxProgramResumeBytes is the report size that every terminal accepts.
const maxProgramResumeBytes = 2048

// takeProgramResumeToken removes the token from the environment and returns
// it. Pi must not get it: Pi would report its own command, which starts Pi
// without the runtime of the agent, and Galpon then refuses each prompt.
func takeProgramResumeToken() string {
	token := os.Getenv(programResumeTokenVariable)
	_ = os.Unsetenv(programResumeTokenVariable)
	return token
}

// reportProgramResume tells the terminal to run command after it restarts,
// for as long as this process runs. No report removes the command: Pi exits
// in the same way when the person quits it and when the terminal ends, and the
// terminal needs the command in the second case. The terminal drops it when
// this process exits before the terminal does.
func reportProgramResume(token string, command []string) {
	if token == "" || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	if report := programResumeReport(token, os.Getpid(), time.Now(), command); report != "" {
		_, _ = io.WriteString(os.Stdout, report)
	}
}

// programResumeReport is empty when the protocol cannot carry the command.
func programResumeReport(token string, pid int, at time.Time, command []string) string {
	encoded := make([]string, len(command))
	for index, argument := range command {
		if !utf8.ValidString(argument) || strings.ContainsFunc(argument, unicode.IsControl) {
			return ""
		}
		encoded[index] = base64.StdEncoding.EncodeToString([]byte(argument))
	}
	body := fmt.Sprintf("pid=%d:time=%d:argv=%s", pid, at.Unix(), strings.Join(encoded, ","))
	mac := sha256.Sum256([]byte(body + ":" + token))
	report := "\x1b]7577;" + body + ":mac=" + hex.EncodeToString(mac[:]) + "\x1b\\"
	if len(report) > maxProgramResumeBytes {
		return ""
	}
	return report
}
