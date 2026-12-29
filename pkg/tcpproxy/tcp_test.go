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
	"bytes"
	"encoding/binary"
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
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("setting a deadline: %v", err)
	}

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

	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("reading after Handle returned: got %v, want io.EOF (the connection closed)", err)
	}
}

// runHandle starts Handle on one end of a pipe, writes each chunk to the
// other end with a pause between them, so that Handle sees them as separate
// reads, and returns the buffer Handle passed to the ClientHello parser.
func runHandle(t *testing.T, chunks ...[]byte) []byte {
	t.Helper()

	orig := getHostname
	t.Cleanup(func() { getHostname = orig })

	got := make(chan []byte, 1)
	getHostname = func(data []byte) (string, error) {
		got <- bytes.Clone(data)
		return "", errors.New("stub parser")
	}

	server, client := net.Pipe()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("setting a deadline: %v", err)
	}

	// With no default backend, Handle returns once the parser has run.
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&TCPProxy{}).Handle(server)
	}()

	for _, c := range chunks {
		if _, err := client.Write(c); err != nil {
			t.Fatalf("writing to the connection: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Handle did not return")
	}

	select {
	case data := <-got:
		return data
	default:
		t.Fatal("Handle did not call the parser")
		return nil
	}
}

// tlsRecord returns a TLS handshake record whose body is n bytes long.
func tlsRecord(n uint16) []byte {
	rec := make([]byte, tlsHeaderLength+int(n))
	rec[0], rec[1], rec[2] = tlsRecordTypeHandshake, 0x03, 0x01
	binary.BigEndian.PutUint16(rec[3:tlsHeaderLength], n)
	for i := tlsHeaderLength; i < len(rec); i++ {
		rec[i] = 0xaa
	}
	return rec
}

// TestHandleReadsWholeClientHello checks that Handle passes the whole
// ClientHello record to the parser however the client's writes split it:
// small hellos, hellos with a post-quantum key share that are larger than one
// TCP segment, and hellos of the largest record size.
func TestHandleReadsWholeClientHello(t *testing.T) {
	tests := []struct {
		name   string
		length uint16
		splits []int // offsets at which to split the record into writes
	}{
		{name: "small in one write", length: 300},
		{name: "small with the header split", length: 300, splits: []int{3, 103}},
		{name: "post-quantum key share across two segments", length: 1800, splits: []int{1460}},
		{name: "largest record", length: 16384, splits: []int{8000}}, // tlsMaxMessageLength
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := tlsRecord(tt.length)
			var chunks [][]byte
			prev := 0
			for _, s := range tt.splits {
				chunks = append(chunks, rec[prev:s])
				prev = s
			}
			chunks = append(chunks, rec[prev:])

			data := runHandle(t, chunks...)
			if !bytes.Equal(data[:len(rec)], rec) {
				t.Fatalf("the parser did not get the whole %d-byte record", len(rec))
			}
		})
	}
}

// TestHandleDoesNotWaitOnNonTLS checks that input that is not a TLS handshake
// record, such as plain HTTP sent to the TLS port, reaches the parser at once
// instead of Handle waiting for a record length read from its bytes.
func TestHandleDoesNotWaitOnNonTLS(t *testing.T) {
	req := []byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")
	data := runHandle(t, req)
	if !bytes.HasPrefix(data, req) {
		t.Fatalf("the parser got %q, want it to start with %q", data[:len(req)], req)
	}
}
