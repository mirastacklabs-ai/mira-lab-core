// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// apply and demo_fix take two calls: the first returns a notice and a one-time token and changes nothing; the second
// runs only if it repeats exactly what was announced. The tutor can then not announce one thing and run another.

const (
	noticeTTL  = 10 * time.Minute
	maxPending = 8
)

// pending is what one notice announced. task lists every task the run will mark.
type pending struct {
	tool, node, cmd, task string
	exp                   time.Time
}

// announce records p and returns the result that carries its notice and token.
func (t *tutor) announce(p pending, line string) (*mcp.CallToolResult, any, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, nil, err
	}
	token := hex.EncodeToString(b)
	t.mu.Lock()
	if len(t.pend) >= maxPending {
		oldest := ""
		for k, v := range t.pend {
			if oldest == "" || v.exp.Before(t.pend[oldest].exp) {
				oldest = k
			}
		}
		delete(t.pend, oldest)
	}
	p.exp = t.now().Add(noticeTTL)
	t.pend[token] = p
	t.mu.Unlock()
	return jsonText(struct {
		Status  string `json:"status"`
		Notice  string `json:"notice"`
		Confirm string `json:"confirm"`
		Next    string `json:"next"`
	}{"not run yet", line, token, "Write the notice to the learner as text in your reply now, then call " + p.tool +
		" again with the same arguments and confirm set to this token."})
}

// confirmed spends token and reports whether it announced exactly want.
func (t *tutor) confirmed(token string, want pending) error {
	t.mu.Lock()
	p, ok := t.pend[token]
	delete(t.pend, token)
	now := t.now()
	t.mu.Unlock()
	if ok && now.Before(p.exp) {
		want.exp = p.exp
		if p == want {
			return nil
		}
	}
	return fmt.Errorf("the notice for this call is missing or expired; call %s again without confirm and give the "+
		"learner the new notice", want.tool)
}

func demoNotice(task string) string {
	return fmt.Sprintf("I'll run the solution steps of task %[1]s now. This changes the lab and marks %[1]s as "+
		"assisted: its checks stop counting as your passes and all its hints count as revealed. It can take up to a "+
		"few minutes; redo_task lets you earn it again.", task)
}

// applyTasks are the tasks apply marks: the named one and the course's current one.
func applyTasks(named, current string) []string {
	var out []string
	for _, x := range []string{named, current} {
		if x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func applyNotice(node, cmd string, tasks []string) string {
	marks := ""
	if len(tasks) > 0 {
		marked := tasks[0]
		if len(tasks) > 1 {
			marked += " (and the current task " + strings.Join(tasks[1:], ", ") + ")"
		}
		marks = " and marks " + marked + " as assisted: their checks stop counting as your passes and all their " +
			"hints count as revealed"
	}
	return fmt.Sprintf("I'll run \"%s\" as root on node %s now. This changes the lab%s. It takes a few seconds.",
		cmd, node, marks)
}
