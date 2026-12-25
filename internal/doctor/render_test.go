// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// mixedReport is a fixed PASS, WARN and FAIL mix: the renderers are tested apart from the checks, so the goldens
// (copied from clab-mira-rdma, whose checks they show) stay as they are.
func mixedReport() Report {
	return Report{Summary: Summary{Pass: 8, Warn: 3, Fail: 1}, Checks: []Result{
		{"os", "Operating system", Pass, "linux", ""},
		{"kernel.version", "Kernel version", Pass, "6.8.0-45-generic", ""},
		{"kernel.module.rdma_rxe", "Soft-RoCE module (rdma_rxe)", Warn, "available but not loaded", "sudo modprobe rdma_rxe"},
		{"kernel.module.siw", "Soft-iWARP module (siw)", Fail, "not found for kernel 6.8.0-45-generic",
			"Ubuntu: sudo apt-get install linux-modules-extra-$(uname -r)"},
		{"kernel.rxe_netns", "rxe network-namespace support", Pass, "rxe is netns-aware", ""},
		{"kernel.af_xdp", "AF_XDP sockets", Pass, "socket(AF_XDP) succeeded", ""},
		{"kernel.ebpf", "eBPF / XDP kernel config", Pass, "BPF_SYSCALL and XDP_SOCKETS enabled; bpffs present", ""},
		{"tool.docker", "docker", Pass, "/usr/bin/docker", ""},
		{"tool.containerlab", "containerlab", Warn, "containerlab not found in PATH", containerlabFix},
		{"tool.rdma", "iproute2 rdma", Pass, "/usr/bin/rdma", ""},
		{"resources.memory", "Memory", Warn, "8.0 GiB (16 GiB recommended)",
			"larger labs may run out of memory; 16 GiB or more is recommended"},
		{"resources.cpu", "CPUs", Pass, "8 CPUs", ""},
	}}
}

func TestJSONGolden(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSON(&b, mixedReport()); err != nil {
		t.Fatal(err)
	}
	golden(t, "mixed.json.golden", b.Bytes())

	var back map[string]json.RawMessage
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back["checks"] == nil || back["summary"] == nil {
		t.Errorf("unexpected top-level keys: %v", back)
	}
}

func TestTableGolden(t *testing.T) {
	var b bytes.Buffer
	if err := WriteTable(&b, mixedReport(), false); err != nil {
		t.Fatal(err)
	}
	golden(t, "mixed.table.golden", b.Bytes())
}

func TestTableColor(t *testing.T) {
	var plain, colored bytes.Buffer
	rep := mixedReport()
	_ = WriteTable(&plain, rep, false)
	_ = WriteTable(&colored, rep, true)
	if strings.Contains(plain.String(), "\x1b[") {
		t.Error("plain output has escapes")
	}
	if !strings.Contains(colored.String(), "\x1b[31mFAIL") {
		t.Error("colored output lacks red FAIL")
	}
}
