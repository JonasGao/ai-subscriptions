//go:build linux

package script

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const mib = 1024 * 1024

// applyMemoryLimit turns the provider's memory ceiling into a hard RLIMIT_DATA
// value for this child process. It must run as the child's first action,
// before the script is read or evaluated.
//
// Why RLIMIT_DATA: Go 1.27 reserves about 1.2 GiB of PROT_NONE virtual address
// space at startup and ~40 MiB of writable data (~7 MiB RSS). RLIMIT_AS counts
// the reserved address space, so small caps reject new mappings immediately
// while existing reserved arenas still grow unboundedly; RLIMIT_DATA counts
// writable private mappings, which grow in lockstep with the Go heap as the
// script allocates (measured at ~1:1, plus ~8% GC/object overhead). We read
// the current writable-data baseline (child baseline is ~40-46 MiB) and add a
// derived JS heap budget so the child's total RSS stays close to the
// configured ceiling rather than ceiling + Go baseline.
func applyMemoryLimit(limitMiB int) error {
	if limitMiB <= 0 {
		return fmt.Errorf("invalid script memory limit: %d MiB", limitMiB)
	}
	vmData, vmRSS, err := readProcStatus()
	if err != nil {
		return fmt.Errorf("read memory baseline: %w", err)
	}
	budget := float64(limitMiB)*mib - vmRSS
	if budget < float64(mib) {
		budget = float64(mib)
	}
	// Measured heap overhead: ~8% GC/object overhead plus ~1 MiB slack.
	allocBudget := budget/1.10 - float64(mib)
	if allocBudget < float64(mib) {
		allocBudget = float64(mib)
	}
	// Go maps its heap in coarse arena chunks and needs ~32 MiB of writable
	// data headroom beyond the live heap before the next arena can be mapped;
	// without it the child OOMs at a small fraction of the configured budget.
	const arenaHeadroom = 32 * mib
	limitBytes := uint64(vmData + allocBudget + arenaHeadroom)
	limit := syscall.Rlimit{Cur: limitBytes, Max: limitBytes}
	if err := syscall.Setrlimit(syscall.RLIMIT_DATA, &limit); err != nil {
		return fmt.Errorf("set rlimit: %w", err)
	}
	return nil
}

func readProcStatus() (vmData, vmRSS float64, err error) {
	file, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "VmData:") {
			vmData = parseStatusKB(line)
		} else if strings.HasPrefix(line, "VmRSS:") {
			vmRSS = parseStatusKB(line)
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, 0, err
	}
	if vmData == 0 {
		return 0, 0, fmt.Errorf("VmData missing from /proc/self/status")
	}
	return vmData, vmRSS, nil
}

func parseStatusKB(line string) float64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	kb, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}
