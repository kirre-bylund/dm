package dungeon

import (
	"fmt"
	"strings"
)

// The edit shows its own diff, because the operator asked for a surgical
// change and the proof is the lines that moved.

type diffOp struct {
	kind byte // ' ', '-' or '+'
	text string
}

func lineDiff(before, after []string) []diffOp {
	n, m := len(before), len(after)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case before[i] == after[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case before[i] == after[j]:
			ops = append(ops, diffOp{' ', before[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, diffOp{'-', before[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', after[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', before[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', after[j]})
	}
	return ops
}

// unifiedDiff prints only the changed neighbourhood, the way git does.
func unifiedDiff(path string, before, after []string, context int) string {
	ops := lineDiff(before, after)
	var b strings.Builder
	var changed []int
	for i, op := range ops {
		if op.kind != ' ' {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return ""
	}
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", path, path)

	starts := make([][2]int, len(ops))
	oldNo, newNo := 1, 1
	for i, op := range ops {
		starts[i] = [2]int{oldNo, newNo}
		switch op.kind {
		case ' ':
			oldNo++
			newNo++
		case '-':
			oldNo++
		case '+':
			newNo++
		}
	}

	for i := 0; i < len(changed); {
		first := changed[i]
		last := first
		i++
		for i < len(changed) && changed[i]-last <= 2*context+1 {
			last = changed[i]
			i++
		}
		from, to := first-context, last+context
		if from < 0 {
			from = 0
		}
		if to > len(ops)-1 {
			to = len(ops) - 1
		}
		oldCount, newCount := 0, 0
		for k := from; k <= to; k++ {
			switch ops[k].kind {
			case ' ':
				oldCount++
				newCount++
			case '-':
				oldCount++
			case '+':
				newCount++
			}
		}
		oldStart, newStart := starts[from][0], starts[from][1]
		if oldCount == 0 {
			oldStart--
		}
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := from; k <= to; k++ {
			b.WriteByte(ops[k].kind)
			b.WriteString(ops[k].text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
