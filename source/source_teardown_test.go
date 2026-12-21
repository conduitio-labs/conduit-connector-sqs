// Copyright © 2026 Meroxa, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package source

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/conduitio-labs/conduit-connector-sqs/spec"
	"github.com/conduitio/conduit-commons/config"
	sdk "github.com/conduitio/conduit-connector-sdk"
	"github.com/matryer/is"
	"go.uber.org/goleak"
)

// stuckSQS is a fake SQS endpoint. GetQueueUrl answers at once; ReceiveMessage
// blocks (a long poll that never gets a message) until the client goes away.
// It records DeleteMessage calls so tests can assert nothing is deleted.
type stuckSQS struct {
	*httptest.Server
	receives atomic.Int32
	deletes  atomic.Int32
}

func newStuckSQS(t *testing.T) *stuckSQS {
	t.Helper()
	f := &stuckSQS{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain the body: the server only notices a client disconnect (and
		// cancels r.Context) once the request body has been read.
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.GetQueueUrl":
			w.Header().Set("Content-Type", "application/x-amz-json-1.0")
			_, _ = w.Write([]byte(`{"QueueUrl":"` + "http://" + r.Host + `/000000000000/q"}`))
		case "AmazonSQS.ReceiveMessage":
			f.receives.Add(1)
			select {
			case <-r.Context().Done():
			case <-time.After(time.Minute):
			}
		case "AmazonSQS.DeleteMessage":
			f.deletes.Add(1)
			w.Header().Set("Content-Type", "application/x-amz-json-1.0")
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	return f
}

func openStuckSource(ctx context.Context, t *testing.T, url string, extra map[string]string) sdk.Source {
	t.Helper()
	is := is.New(t)

	cfg := config.Config{
		"aws.accessKeyId":     "x",
		"aws.secretAccessKey": "x",
		"aws.region":          "us-east-1",
		"aws.url":             url,
		"aws.queue":           "q",
		"aws.waitTimeSeconds": "20",
	}
	for k, v := range extra {
		cfg[k] = v
	}

	src := NewSource()
	is.NoErr(sdk.Util.ParseConfig(ctx, cfg, src.Config(), spec.Spec().SourceParams))
	is.NoErr(src.Open(ctx, nil))
	return src
}

func teardownWithin(t *testing.T, src sdk.Source, d time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- src.Teardown(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("teardown failed: %v", err)
		}
	case <-time.After(d):
		t.Fatalf("Teardown did not return within %v while ReceiveMessage was in flight", d)
	}
}

// TestSource_Teardown_WhileLongPollInFlight runs the source behind the SDK's
// middleware with read-ahead on (the case where the SDK's Teardown waits for the
// reader) and checks that Teardown returns promptly while ReceiveMessage is
// blocked, deletes nothing, and leaks no goroutines.
func TestSource_Teardown_WhileLongPollInFlight(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())

	fake := newStuckSQS(t)
	defer fake.Close()
	ctx := context.Background()
	src := openStuckSource(ctx, t, fake.URL, map[string]string{
		"sdk.batch.size":  "5",
		"sdk.batch.delay": "50ms",
	})

	// ReadN starts the read-ahead goroutine's first Read, which blocks in the
	// long poll.
	go func() { _, _ = src.ReadN(ctx, 5) }()
	for fake.receives.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}

	teardownWithin(t, src, 5*time.Second)
	// Invariant 1: a message that was not acked downstream is never deleted.
	if n := fake.deletes.Load(); n != 0 {
		t.Fatalf("expected no DeleteMessage calls at teardown, got %d", n)
	}
	fake.CloseClientConnections()
}

// TestSource_Read_ReturnsOnContextCancel covers the batching-off path, where the
// engine (the SDK adapter) owns the read context and cancels it at Teardown: the
// long poll must return as soon as the context is cancelled.
func TestSource_Read_ReturnsOnContextCancel(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())

	fake := newStuckSQS(t)
	defer fake.Close()
	src := openStuckSource(context.Background(), t, fake.URL, nil)

	readCtx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, err := src.Read(readCtx); errc <- err }()
	for fake.receives.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("expected an error from a cancelled read")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadN did not return after its context was cancelled")
	}
	teardownWithin(t, src, 5*time.Second)
}

// TestSource_TeardownWithoutOpen checks Teardown is safe when Open never ran.
func TestSource_TeardownWithoutOpen(t *testing.T) {
	is := is.New(t)
	is.NoErr(NewSource().Teardown(context.Background()))
}
