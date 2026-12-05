package http

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

func PrintLogin(message string) {
	fmt.Fprintln(os.Stderr, message)
}

// ReadSecret reads bounded hidden terminal input or a single line from stdin.
// Only explicit login calls may invoke it; request authentication never does.
func ReadSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)

	if term.IsTerminal(int(os.Stdin.Fd())) {
		value, err := term.ReadPassword(int(os.Stdin.Fd()))

		fmt.Fprintln(os.Stderr)

		if err != nil {
			return "", errors.New("could not read API key")
		}

		return strings.TrimSpace(string(value)), nil
	}

	value, err := bufio.NewReader(io.LimitReader(os.Stdin, 16385)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) || len(value) > 16384 {
		return "", errors.New("could not read a bounded API key from stdin")
	}

	return strings.TrimSpace(value), nil
}
