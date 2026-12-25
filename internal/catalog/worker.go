package catalog

import (
	"bufio"
	"context"
	"encoding/gob"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"time"

	"github.com/wlyzqm/SuSearch/internal/doc"
)

// A child of the same executable can be stopped even when a parser is
// stuck inside an unfamiliar document. Only one document is in flight.
type chunk struct {
	Rows           [][2]string
	Warning, Error string
	Done           bool
}

func RunWorker() {
	debug.SetMemoryLimit(220 << 20)
	limitWorker()
	in := gob.NewDecoder(os.Stdin)
	out := gob.NewEncoder(os.Stdout)
	rows := make([][2]string, 0, 256)
	var path string
	for in.Decode(&path) == nil {
		// Amortize the pipe and decoding costs for short spreadsheet rows.
		size := 0
		flush := func(msg chunk) error {
			msg.Rows = rows
			err := out.Encode(msg)
			clear(rows)
			rows = rows[:0]
			size = 0
			return err
		}
		warning, err := doc.Extract(path, func(loc, body string) error {
			rows = append(rows, [2]string{loc, body})
			size += len(loc) + len(body)
			if len(rows) == cap(rows) || size >= 48<<10 {
				return flush(chunk{})
			}
			return nil
		})
		end := chunk{Warning: warning, Done: true}
		if err != nil {
			end.Error = err.Error()
		}
		if flush(end) != nil {
			return
		}
	}
}

type worker struct {
	cmd   *exec.Cmd
	pipe  io.WriteCloser
	in    *gob.Encoder
	out   *gob.Decoder
	count int
	wait  time.Duration
}

func (w *worker) stop() {
	if w.cmd == nil {
		return
	}
	w.pipe.Close()
	w.cmd.Process.Kill()
	w.cmd.Wait()
	*w = worker{}
}
func (w *worker) start(ctx context.Context, tempDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, "--worker")
	// Only the document parser needs a private scratch directory. The UI
	// and applications launched from it must keep the Windows environment.
	cmd.Env = append(cmd.Environ(), "TMP="+tempDir, "TEMP="+tempDir, "TMPDIR="+tempDir)
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	reader, err := cmd.StdoutPipe()
	if err != nil {
		pipe.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	w.cmd = cmd
	w.pipe = pipe
	w.in = gob.NewEncoder(pipe)
	w.out = gob.NewDecoder(bufio.NewReaderSize(reader, 64<<10))
	return nil
}
func (w *worker) extract(path string, emit func(string, string) error) (string, error) {
	w.count++
	w.wait = 0
	process := w.cmd.Process
	timer := time.AfterFunc(90*time.Second, func() { process.Kill() })
	defer timer.Stop()
	if err := w.in.Encode(path); err != nil {
		w.stop()
		return "", err
	}
	last := time.Now()
	for {
		var msg chunk
		received := time.Now()
		err := w.out.Decode(&msg)
		w.wait += time.Since(received)
		if err != nil {
			w.stop()
			return "", errors.New("解析进程中断，可能超时或超过内存限制")
		}
		for _, row := range msg.Rows {
			if err := emit(row[0], row[1]); err != nil {
				w.stop()
				return "", err
			}
		}
		if msg.Done {
			if msg.Error != "" {
				return "", errors.New(msg.Error)
			}
			return msg.Warning, nil
		}
		if time.Since(last) > time.Second {
			timer.Reset(90 * time.Second)
			last = time.Now()
		}
	}
}

const workerLimit = 384
