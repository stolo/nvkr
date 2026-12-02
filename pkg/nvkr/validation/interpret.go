// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// GoTestJSONInterpreter decides a verdict from `go test -json` events on the
// suite command's standard output.
const GoTestJSONInterpreter = "go-test-json/v1"

// resultInterpreter decides a suite's verdict from its kept output. Result
// interpreters are compiled in, because each decides what passed means, and are
// named with a version. Each owns one settings block of Results.
type resultInterpreter struct {
	// check validates the interpreter's own settings in a registration.
	check func(Results) error
	// decide returns why the results are rejected, or "" when they pass, and
	// an error when the output could not be read or ctx ended.
	decide func(ctx context.Context, output io.Reader, results Results) (string, error)
}

// resultInterpreters holds every interpreter a registration may declare.
var resultInterpreters = map[string]resultInterpreter{
	GoTestJSONInterpreter: {check: checkGoTestJSON, decide: decideGoTestJSON},
}

// checkGoTestJSON requires go-test-json/v1's settings block.
func checkGoTestJSON(results Results) error {
	if results.GoTestJSON == nil {
		return usage("results.goTestJSON is required by " + GoTestJSONInterpreter)
	}
	if !validList(results.GoTestJSON.RequiredPackages, false, validGoPackage) {
		return usage("results.goTestJSON.requiredPackages requires 1..64 unique Go package paths")
	}
	return nil
}

func decideGoTestJSON(ctx context.Context, output io.Reader, results Results) (string, error) {
	return interpretGoTestJSON(ctx, output, results.GoTestJSON.RequiredPackages)
}

// maxGoTestEventBytes bounds one output line.
const maxGoTestEventBytes = 16 << 20

// maxSuiteOutputBytes bounds the copy of a test command's output kept for its
// interpreter. The output stream itself is not bounded.
const maxSuiteOutputBytes = 256 << 20

// interpretGoTestJSON returns why the report is rejected, or "" when it
// passes: any failed or skipped test or package, no top-level test, a
// top-level test run or package start without its own pass, a pass without a
// run or start, a failed build, a malformed event, or a required package
// without a passing top-level test. Benchmarks are not top-level tests. Lines
// that do not start with '{' are ignored, and so is build output, which names
// an import path, not a package. A report that cannot be read, or a canceled
// ctx, is an error rather than a rejection. Package membership is a guard, not
// an upstream inventory of required tests, so completeness stays unknown.
func interpretGoTestJSON(ctx context.Context, input io.Reader, required []string) (string, error) {
	type key struct{ Package, Test string }
	// Each run or start awaits its own pass, since -count and -cpu repeat
	// tests and a combined report can repeat packages.
	runs, starts := map[key]int{}, map[string]int{}
	tested, passed := map[string]bool{}, map[string]bool{}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64*1024), maxGoTestEventBytes)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		event, ok := parseGoTestEvent(line)
		switch {
		case !ok:
			return "malformed test event", nil
		case event.Action == "build-output":
			continue
		case event.Action == "build-fail":
			return "build-fail: " + event.ImportPath, nil
		case event.Package == "":
			return "malformed test event", nil
		case event.Action == "fail" || event.Action == "skip":
			return event.Action + ": " + event.Package, nil
		}
		if !event.HasTest {
			switch event.Action {
			case "start":
				starts[event.Package]++
			case "pass":
				if starts[event.Package] == 0 {
					return "incomplete test or package results", nil
				}
				starts[event.Package]--
				passed[event.Package] = true
			}
			continue
		}
		// A passing benchmark reports a run but no pass, so benchmarks are not
		// top-level tests; a failed or skipped one was rejected above.
		if strings.HasPrefix(event.Test, "Benchmark") || strings.Contains(event.Test, "/") {
			continue
		}
		k := key{event.Package, event.Test}
		switch event.Action {
		case "run":
			runs[k]++
		case "pass":
			if runs[k] == 0 {
				return "incomplete test or package results", nil
			}
			runs[k]--
			tested[event.Package] = true
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return "reading test events: " + err.Error(), nil
		}
		return "", err
	}
	if len(runs) == 0 {
		return "no tests ran", nil
	}
	for _, outstanding := range runs {
		if outstanding != 0 {
			return "incomplete test or package results", nil
		}
	}
	for _, outstanding := range starts {
		if outstanding != 0 {
			return "incomplete test or package results", nil
		}
	}
	for pkg := range tested {
		if !passed[pkg] {
			return "incomplete test or package results", nil
		}
	}
	for _, pkg := range required {
		if !tested[pkg] {
			return "required package has no passing test: " + pkg, nil
		}
	}
	return "", nil
}

// goTestRecord is one go test -json event, read by exact field name as
// test2json writes them.
type goTestRecord struct {
	Action, Package, Test, ImportPath string
	// HasTest reports a Test field, which names a test and is never empty.
	HasTest bool
}

// parseGoTestEvent reads one event, or reports it malformed: Action must be a
// non-empty string and Test, when present, a non-empty string. A field that
// is not a string reads as empty.
func parseGoTestEvent(line string) (goTestRecord, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &fields) != nil {
		return goTestRecord{}, false
	}
	text := func(name string) (string, bool) {
		raw, present := fields[name]
		var value string
		_ = json.Unmarshal(raw, &value)
		return value, present
	}
	var event goTestRecord
	event.Action, _ = text("Action")
	event.Package, _ = text("Package")
	event.ImportPath, _ = text("ImportPath")
	event.Test, event.HasTest = text("Test")
	if event.Action == "" || event.HasTest && event.Test == "" {
		return goTestRecord{}, false
	}
	return event, true
}
