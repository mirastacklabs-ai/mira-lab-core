// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// streams are the standard streams of one Run. in is shared, so nothing buffered for one prompt is lost to the next.
type streams struct {
	in       *bufio.Reader
	out, err io.Writer
}

func newStreams(stdin io.Reader, stdout, stderr io.Writer) streams {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	return streams{in: bufio.NewReader(stdin), out: stdout, err: stderr}
}

// confirm prompts on stderr and reads one line; anything but a "y..." answer (end of input too) is a no.
func (s streams) confirm(prompt string) bool {
	_, _ = fmt.Fprint(s.err, prompt)
	line, _ := s.in.ReadString('\n')
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
}
