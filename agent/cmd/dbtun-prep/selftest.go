package main

import (
	"bytes"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/pipilink/dbtun/agent/internal/oscheck"
)

// cmdSelftest — работает ли dbtun-prep на этом сервере: файлы, запуск программ, сеть (только локально), случайные
// числа. Установщик запускает её до установки: на ядре, которое рантайм Go не поддерживает, он падает именно здесь
// (первое открытие файла), а не у клиента посреди pack или reveal.
func cmdSelftest(args []string) error {
	fs := flag.NewFlagSet("selftest", flag.ContinueOnError)
	dir := fs.String("dir", os.TempDir(), "directory for a temporary file")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("selftest takes no arguments")
	}
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"files", func() error { return selftestFiles(*dir) }},
		{"programs", selftestExec},
		{"network", selftestLoopback},
		{"randomness", func() error { _, err := io.ReadFull(rand.Reader, make([]byte, 32)); return err }},
	} {
		if err := step.run(); err != nil {
			return fmt.Errorf("selftest %s: %w", step.name, err)
		}
	}
	note := ""
	if v, ok := oscheck.Parse(oscheck.Release()); ok && v.Less(oscheck.Official) {
		note = fmt.Sprintf(" (Linux kernel %s: older than %s, the Go minimum — checked here)", v, oscheck.Official)
	}
	fmt.Printf("selftest ok: files, programs, network, randomness%s\n", note)
	return nil
}

func selftestFiles(dir string) error {
	d, err := os.MkdirTemp(dir, ".dbtun-selftest-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(d)
	f := filepath.Join(d, "probe")
	want := []byte("dbtun selftest\n")
	if err := os.WriteFile(f, want, 0o600); err != nil {
		return err
	}
	got, err := os.ReadFile(f)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%s: read back differs", f)
	}
	return nil
}

func selftestExec() error {
	return exec.Command("/bin/sh", "-c", "exit 0").Run()
}

func selftestLoopback() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		_, err = c.Write([]byte("ok"))
		done <- err
	}()
	c, err := net.DialTimeout("tcp", ln.Addr().String(), 10*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	b := make([]byte, 2)
	if _, err := io.ReadFull(c, b); err != nil {
		return err
	}
	if string(b) != "ok" {
		return fmt.Errorf("loopback: got %q", b)
	}
	return <-done
}
