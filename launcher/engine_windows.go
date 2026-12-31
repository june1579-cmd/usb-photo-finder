package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// engine 은 켜 둔 Python. 한 줄에 하나씩 JSON 으로 이야기하고, 말길(stdin)이 끊기면 스스로 끝난다.
type engine struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	mu   sync.Mutex
	done chan struct{}
	err  tail
}

// tail 은 마지막에 남긴 말만 들고 있는다.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.b = append(t.b, p...); len(t.b) > 1500 {
		t.b = t.b[len(t.b)-1500:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.b), "?"))
}

// cage 는 이 프로그램이 어떻게 끝나든 엔진도 함께 끝나게 묶는 상자다. 일꾼은 엔진이 끝나면 스스로 끝나고, 엔진이 연 다른 프로그램(사진 보기, 컷박스)은 묶지 않는다.
var cage = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK}}
	_, _ = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return job
})

func startEngine(home, data string, heard func(map[string]any, func(map[string]any))) (*engine, error) {
	run := filepath.Join(home, "runtime")
	app, err := putApp(run)
	if err != nil {
		return nil, err
	}
	e := &engine{done: make(chan struct{})}
	e.cmd = exec.Command(filepath.Join(run, "pythonw.exe"), "-X", "utf8", filepath.Join(app, "run.py"), "--host")
	e.cmd.Dir = run
	e.cmd.Env = append(os.Environ(), "SORTBOX_DIR="+home, "SORTBOX_DATA="+data, "PYTHONIOENCODING=utf-8")
	e.cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	e.cmd.Stderr = &e.err
	out, err := e.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if e.in, err = e.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err = e.cmd.Start(); err != nil {
		return nil, err
	}
	if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(e.cmd.Process.Pid)); err == nil {
		_ = windows.AssignProcessToJobObject(cage(), h)
		_ = windows.CloseHandle(h)
	}
	go func() {
		r := bufio.NewReaderSize(out, 1<<16)
		for {
			line, err := r.ReadBytes('\n')
			var m map[string]any
			if json.Unmarshal(line, &m) == nil {
				heard(m, e.say)
			}
			if err != nil {
				break
			}
		}
		_ = e.cmd.Wait()
		close(e.done)
	}()
	return e, nil
}

func (e *engine) say(m map[string]any) {
	b, _ := json.Marshal(m)
	e.mu.Lock()
	defer e.mu.Unlock()
	_, _ = e.in.Write(append(b, '\n'))
}

func (e *engine) wait() string {
	<-e.done
	return e.err.String()
}

// close 는 말길을 닫고 엔진이 하던 파일을 마칠 때까지 기다린다.
func (e *engine) close() {
	e.mu.Lock()
	_ = e.in.Close()
	e.mu.Unlock()
	select {
	case <-e.done:
	case <-time.After(100 * time.Second):
		_ = e.cmd.Process.Kill()
	}
}
