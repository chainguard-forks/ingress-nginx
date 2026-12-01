/*
Copyright 2026 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package tcpproxy

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// TestHandleRecoversFromParserPanic replaces the ClientHello parser with a
// stub that panics, and checks that Handle recovers the panic and closes the
// connection instead of letting the panic end the process.
func TestHandleRecoversFromParserPanic(t *testing.T) {
	orig := getHostname
	t.Cleanup(func() { getHostname = orig })

	called := make(chan struct{}, 1)
	getHostname = func([]byte) (string, error) {
		called <- struct{}{}
		panic("stub parser panic")
	}

	server, client := net.Pipe()
	defer client.Close()

	p := &TCPProxy{}
	escaped := make(chan any, 1)
	go func() {
		defer func() { escaped <- recover() }()
		p.Handle(server)
	}()

	if _, err := client.Write([]byte("not a ClientHello")); err != nil {
		t.Fatalf("writing to the connection: %v", err)
	}

	select {
	case r := <-escaped:
		if r != nil {
			t.Fatalf("the panic escaped Handle: %v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Handle did not return")
	}

	select {
	case <-called:
	default:
		t.Fatal("Handle did not call the parser")
	}

	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("setting a read deadline: %v", err)
	}
	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("reading after Handle returned: got %v, want io.EOF (the connection closed)", err)
	}
}
