package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
)

const (
	colBlue   = "\x1b[38;2;122;162;247m"
	colCyan   = "\x1b[38;2;125;207;255m"
	colGreen  = "\x1b[38;2;158;206;106m"
	colAmber  = "\x1b[38;2;224;175;104m"
	colRed    = "\x1b[38;2;247;118;142m"
	colPurple = "\x1b[38;2;187;154;247m"
	colGray   = "\x1b[38;2;86;95;137m"
)

var colorOn = detectColor()

func detectColor() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if v := os.Getenv("CLICOLOR_FORCE"); v != "" && v != "0" {
		return true
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func paint(codes, s string) string {
	if !colorOn || s == "" {
		return s
	}
	return codes + s + ansiReset
}

func pad(s string, w int, codes string) string {
	if len(s) >= w {
		return paint(codes, s)
	}
	return paint(codes, s+strings.Repeat(" ", w-len(s)))
}

func statusCell(s string, w int) string { return pad(s, w, statusColor(s)) }

func statusColor(s string) string {
	switch s {
	case "Running", "up", "OK", "live":
		return colGreen
	case "Stopped", "down":
		return colAmber
	default:
		return colGray
	}
}

func header(s string, w int) string { return pad(s, w, colBlue+ansiBold) }

func hi(s string) string     { return paint(ansiBold, s) }
func accent(s string) string { return paint(colCyan, s) }
func ok(s string) string     { return paint(colGreen, s) }
func fail(s string) string   { return paint(colRed, s) }
func purple(s string) string { return paint(colPurple, s) }
func muted(s string) string  { return paint(colGray, s) }
func brand(s string) string  { return paint(ansiBold+colBlue, s) }

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const barCells = 22

type progress struct {
	out   io.Writer
	live  bool
	start time.Time

	mu    sync.Mutex
	label string
	frac  float64
	note  string
	frame int

	stopc chan struct{}
	donec chan struct{}
}

func newProgress(out io.Writer, label string) *progress {
	return &progress{
		out:   out,
		live:  colorOn,
		start: time.Now(),
		label: label,
		frac:  -1,
		stopc: make(chan struct{}),
		donec: make(chan struct{}),
	}
}

func (p *progress) Start() {
	if p.live {
		go p.loop()
	} else {
		p.plain(p.label)
	}
}

func (p *progress) Set(label string, frac float64, note string) {
	p.mu.Lock()
	changed := label != p.label
	p.label, p.frac, p.note = label, frac, note
	p.mu.Unlock()
	if !p.live && changed {
		p.plain(label)
	}
}

func (p *progress) Done(msg string) {
	p.stop()
	if msg != "" {
		fmt.Fprintf(p.out, "%s %s\n", ok("✓"), hi(msg))
	}
}

func (p *progress) Fail(msg string) {
	p.stop()
	if msg != "" {
		fmt.Fprintf(p.out, "%s %s\n", fail("✗"), fail(msg))
	}
}

func (p *progress) loop() {
	t := time.NewTicker(80 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-p.stopc:
			close(p.donec)
			return
		case <-t.C:
			p.mu.Lock()
			p.frame++
			p.mu.Unlock()
			p.render()
		}
	}
}

func (p *progress) render() {
	p.mu.Lock()
	label, frac, note, frame := p.label, p.frac, p.note, p.frame
	p.mu.Unlock()

	line := paint(ansiBold+colBlue, "==>") + " "
	if frac >= 0 {
		line += bar(frac) + " " + paint(colGreen, fmt.Sprintf("%3.0f%%", frac*100)) + " "
	} else {
		line += paint(colCyan, spinnerFrames[frame%len(spinnerFrames)]) + " "
	}
	line += hi(label)
	if note != "" {
		line += " " + muted(note)
	}
	line += " " + muted("("+shortDur(time.Since(p.start))+")")
	fmt.Fprintf(p.out, "\r\x1b[K%s", line)
}

func (p *progress) plain(label string) {
	fmt.Fprintf(p.out, "%s %s\n", paint(ansiBold+colBlue, "==>"), hi(label))
}

func (p *progress) stop() {
	if !p.live {
		return
	}
	close(p.stopc)
	<-p.donec
	fmt.Fprint(p.out, "\r\x1b[K")
}

func bar(frac float64) string {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	filled := int(frac*barCells + 0.5)
	return paint(colCyan, strings.Repeat("█", filled)) + paint(colGray, strings.Repeat("░", barCells-filled))
}

func shortDur(d time.Duration) string {
	d = d.Round(100 * time.Millisecond)
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func fraction(done, total int64) float64 {
	if total <= 0 {
		return -1
	}
	f := float64(done) / float64(total)
	if f > 1 {
		f = 1
	}
	return f
}

func bytesDetail(done, total int64) string {
	if total <= 0 {
		return ""
	}
	return humanBytes(done) + " / " + humanBytes(total)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}
