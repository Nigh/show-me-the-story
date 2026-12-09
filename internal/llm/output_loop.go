package llm

import (
	"errors"
	"slices"
	"unicode"
)

var errOutputLoop = errors.New("model output repeated in a loop; change the model or try again")

type outputLoopDetector struct {
	tail     []rune
	spaceRun int
}

func (d *outputLoopDetector) append(chunk string) bool {
	const maxPeriod = 1024 // shortcut: ignores longer cycles, increase if real outputs need it
	for _, r := range chunk {
		if unicode.IsSpace(r) {
			d.spaceRun = min(d.spaceRun+1, maxPeriod)
		} else {
			d.spaceRun = 0
		}
		d.tail = append(d.tail, r)
		n := len(d.tail)
		if n < 512 {
			continue
		}
		for period := d.spaceRun + 1; period <= min(maxPeriod, n/4); period++ {
			repeats := max(4, (512+period-1)/period)
			if n < repeats*period || r != d.tail[n-period-1] {
				continue
			}
			unit := d.tail[n-period:]
			start := n - repeats*period
			if !slices.Equal(unit, d.tail[n-2*period:n-period]) {
				continue
			}
			match := true
			for i := n - 3*period; i >= start; i -= period {
				if !slices.Equal(unit, d.tail[i:i+period]) {
					match = false
					break
				}
			}
			if match {
				return true
			}
		}
		if n == 8*maxPeriod {
			copy(d.tail, d.tail[4*maxPeriod:])
			d.tail = d.tail[:4*maxPeriod]
		}
	}
	return false
}
