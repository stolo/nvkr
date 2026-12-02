// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package validation

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// A blocking pipe, as an inherited standard error usually is, is reopened as
// this process's own non-blocking descriptor: once the suite returns, none of
// its output is still being written, and the caller's descriptor stays
// blocking.
func TestExecuteStopsWritingABlockingOutputPipe(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe2(fds[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	reader, writer := os.NewFile(uintptr(fds[0]), "reader"), os.NewFile(uintptr(fds[1]), "writer")
	flags, err := unix.FcntlInt(uintptr(fds[1]), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_NONBLOCK != 0 {
		t.Fatalf("fixture pipe is not blocking: %v", err)
	}
	requireSuiteStopsWriting(t, reader, writer)
	if flags, err := unix.FcntlInt(uintptr(fds[0]), unix.F_GETFL, 0); err == nil && flags&unix.O_NONBLOCK != 0 {
		t.Fatal("the caller's pipe was made non-blocking")
	}
}
