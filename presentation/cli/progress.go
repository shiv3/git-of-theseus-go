package cli

import (
	"fmt"
	"os"

	"github.com/schollz/progressbar/v3"
)

type ProgressReporter struct {
	quiet bool
	bar   *progressbar.ProgressBar
}

func NewProgressReporter(quiet bool) *ProgressReporter {
	return &ProgressReporter{
		quiet: quiet,
	}
}

func (p *ProgressReporter) StartPhase(phase string, total int) {
	if p.quiet {
		return
	}

	fmt.Fprintln(os.Stderr, phase+"...")

	if total > 0 {
		p.bar = progressbar.NewOptions(total,
			progressbar.OptionSetDescription(phase),
			progressbar.OptionSetWriter(os.Stderr),
			progressbar.OptionShowCount(),
			progressbar.OptionShowIts(),
		)
	}
}

func (p *ProgressReporter) UpdateProgress(current int) {
	if p.quiet || p.bar == nil {
		return
	}

	p.bar.Set(current)
}

func (p *ProgressReporter) EndPhase() {
	if p.quiet || p.bar == nil {
		return
	}

	p.bar.Finish()
	fmt.Fprintln(os.Stderr)
	p.bar = nil
}
