package install

import (
	"io"
	"time"
)

// Progress reports a user-visible update phase.
type Progress struct {
	Phase      string
	Downloaded int64
	Total      int64
}

// ProgressFunc receives throttled progress updates for one lifecycle operation.
type ProgressFunc func(Progress)

type progressReporter struct {
	fn       ProgressFunc
	lastAt   time.Time
	lastByte int64
	total    int64
	started  bool
}

const progressInterval = 250 * time.Millisecond
const progressBytes = int64(1 << 20)

func (r *progressReporter) downloading(downloaded, total int64, force bool) {
	if r == nil || r.fn == nil {
		return
	}
	if total > 0 {
		r.total = total
	}
	now := time.Now()
	if force || !r.started || now.Sub(r.lastAt) >= progressInterval || downloaded-r.lastByte >= progressBytes {
		r.fn(Progress{Phase: "downloading", Downloaded: downloaded, Total: r.total})
		r.lastAt = now
		r.lastByte = downloaded
		r.started = true
	}
}

func reportPhase(progress ProgressFunc, phase string, completed int64) {
	if progress != nil {
		progress(Progress{Phase: phase, Downloaded: completed, Total: completed})
	}
}

type progressReader struct {
	reader io.Reader
	report *progressReporter
	read   int64
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.read += int64(n)
		r.report.downloading(r.read, 0, false)
	}
	return n, err
}
