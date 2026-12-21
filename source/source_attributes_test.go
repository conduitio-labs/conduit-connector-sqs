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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/conduitio/conduit-commons/opencdc"
	sdk "github.com/conduitio/conduit-connector-sdk"
	"github.com/matryer/is"
)

// messageSQS is a fake SQS endpoint that answers every ReceiveMessage with one
// fixed message and counts DeleteMessage calls.
type messageSQS struct {
	*httptest.Server
	deletes atomic.Int32
}

func newMessageSQS(t *testing.T, attributesJSON string) *messageSQS {
	t.Helper()
	f := &messageSQS{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.GetQueueUrl":
			_, _ = w.Write([]byte(`{"QueueUrl":"http://` + r.Host + `/000000000000/q"}`))
		case "AmazonSQS.ReceiveMessage":
			_, _ = w.Write([]byte(`{"Messages":[{"MessageId":"msg-1","ReceiptHandle":"rh-1","Body":"hello","MessageAttributes":` + attributesJSON + `}]}`))
		case "AmazonSQS.DeleteMessage":
			f.deletes.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	return f
}

// TestSource_Read_BinaryAttribute is the regression test for the nil
// StringValue dereference: a message with a Binary attribute used to panic the
// plugin in Read.
func TestSource_Read_BinaryAttribute(t *testing.T) {
	is := is.New(t)
	fake := newMessageSQS(t, `{"blob":{"DataType":"Binary","BinaryValue":"AQID"}}`)
	defer fake.Close()
	src := openStuckSource(context.Background(), t, fake.URL, nil)
	defer func() { _ = src.Teardown(context.Background()) }()

	rec, err := src.Read(context.Background())
	is.NoErr(err)
	is.Equal(rec.Metadata["blob"], "AQID")
	is.Equal(rec.Metadata["sqs.dataType.blob"], "Binary")
	is.Equal(fake.deletes.Load(), int32(0))
}

var _ sdk.Source = (*Source)(nil)

func TestAttributesToMetadata(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name  string
		attrs map[string]types.MessageAttributeValue
		want  opencdc.Metadata
	}{
		{"none", nil, opencdc.Metadata{}},
		{
			"plain String is unchanged: one key, same value",
			map[string]types.MessageAttributeValue{"a": {DataType: str("String"), StringValue: str("x")}},
			opencdc.Metadata{"a": "x"},
		},
		{
			"empty String value",
			map[string]types.MessageAttributeValue{"a": {DataType: str("String"), StringValue: str("")}},
			opencdc.Metadata{"a": ""},
		},
		{
			"Number",
			map[string]types.MessageAttributeValue{"n": {DataType: str("Number"), StringValue: str("12.5")}},
			opencdc.Metadata{"n": "12.5", "sqs.dataType.n": "Number"},
		},
		{
			"custom String label",
			map[string]types.MessageAttributeValue{"a": {DataType: str("String.json"), StringValue: str(`{}`)}},
			opencdc.Metadata{"a": `{}`, "sqs.dataType.a": "String.json"},
		},
		{
			"custom Number label",
			map[string]types.MessageAttributeValue{"n": {DataType: str("Number.int"), StringValue: str("7")}},
			opencdc.Metadata{"n": "7", "sqs.dataType.n": "Number.int"},
		},
		{
			"Binary",
			map[string]types.MessageAttributeValue{"b": {DataType: str("Binary"), BinaryValue: []byte{0, 1, 0xff}}},
			opencdc.Metadata{"b": "AAH/", "sqs.dataType.b": "Binary"},
		},
		{
			"custom Binary label with dots",
			map[string]types.MessageAttributeValue{"b": {DataType: str("Binary.image.png"), BinaryValue: []byte("png")}},
			opencdc.Metadata{"b": "cG5n", "sqs.dataType.b": "Binary.image.png"},
		},
		{
			"empty Binary",
			map[string]types.MessageAttributeValue{"b": {DataType: str("Binary"), BinaryValue: []byte{}}},
			opencdc.Metadata{"b": "", "sqs.dataType.b": "Binary"},
		},
		{
			"mixed",
			map[string]types.MessageAttributeValue{
				"s": {DataType: str("String"), StringValue: str("x")},
				"b": {DataType: str("Binary"), BinaryValue: []byte("hi")},
			},
			opencdc.Metadata{"s": "x", "b": "aGk=", "sqs.dataType.b": "Binary"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			got, err := attributesToMetadata("m1", tc.attrs)
			is.NoErr(err)
			is.Equal(got, tc.want)
		})
	}
}

func TestAttributesToMetadata_Unsupported(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name  string
		attrs map[string]types.MessageAttributeValue
	}{
		{"nil DataType", map[string]types.MessageAttributeValue{"a": {StringValue: str("x")}}},
		{"unknown DataType", map[string]types.MessageAttributeValue{"a": {DataType: str("Boolean"), StringValue: str("true")}}},
		{"lowercase type", map[string]types.MessageAttributeValue{"a": {DataType: str("string"), StringValue: str("x")}}},
		{"empty DataType", map[string]types.MessageAttributeValue{"a": {DataType: str(""), StringValue: str("x")}}},
		{"String without value", map[string]types.MessageAttributeValue{"a": {DataType: str("String")}}},
		{"Number without value", map[string]types.MessageAttributeValue{"a": {DataType: str("Number.x")}}},
		{"Binary without value", map[string]types.MessageAttributeValue{"a": {DataType: str("Binary")}}},
		{"Binary with only StringValue", map[string]types.MessageAttributeValue{"a": {DataType: str("Binary"), StringValue: str("x")}}},
		{"String list values", map[string]types.MessageAttributeValue{"a": {DataType: str("String"), StringValue: str("x"), StringListValues: []string{"y"}}}},
		{"Binary list values", map[string]types.MessageAttributeValue{"a": {DataType: str("Binary"), BinaryValue: []byte("x"), BinaryListValues: [][]byte{[]byte("y")}}}},
		{"reserved prefix", map[string]types.MessageAttributeValue{"sqs.dataType.a": {DataType: str("String"), StringValue: str("x")}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			// A valid attribute alongside must not be emitted partially.
			tc.attrs["ok"] = types.MessageAttributeValue{DataType: str("String"), StringValue: str("x")}
			got, err := attributesToMetadata("m-42", tc.attrs)
			is.True(err != nil)
			is.Equal(got, opencdc.Metadata(nil))
			var ue *UnsupportedMessageAttributeError
			is.True(errors.As(err, &ue))
			is.True(strings.Contains(err.Error(), ErrCodeUnsupportedMessageAttribute))
			is.True(strings.Contains(err.Error(), `"m-42"`))
			is.True(strings.Contains(err.Error(), "fix:"))
			is.True(ue.Attribute != "ok" && ue.Attribute != "")
		})
	}
}

// TestSource_Read_UnsupportedAttribute: Read fails with the coded error, and
// the message is neither returned as a record nor deleted, so SQS redelivers it
// after the visibility timeout.
func TestSource_Read_UnsupportedAttribute(t *testing.T) {
	is := is.New(t)
	fake := newMessageSQS(t, `{"bad":{"DataType":"Binary"}}`)
	defer fake.Close()
	src := openStuckSource(context.Background(), t, fake.URL, nil)
	defer func() { _ = src.Teardown(context.Background()) }()

	rec, err := src.Read(context.Background())
	is.True(err != nil)
	var ue *UnsupportedMessageAttributeError
	is.True(errors.As(err, &ue))
	is.Equal(ue.Attribute, "bad")
	is.Equal(ue.MessageID, "msg-1")
	is.Equal(rec.Position, opencdc.Position(nil))
	is.Equal(fake.deletes.Load(), int32(0))
}

func TestSource_Read_MalformedMessage(t *testing.T) {
	is := is.New(t)
	s := &Source{savedMessages: []types.Message{{Body: aws.String("no id or receipt handle")}}}

	rec, err := s.Read(context.Background())
	is.True(err != nil)
	is.True(strings.Contains(err.Error(), ErrCodeMalformedMessage))
	is.True(strings.Contains(err.Error(), "fix:"))
	is.Equal(rec.Metadata, nil) // no record exists, so nothing can be acked
}
