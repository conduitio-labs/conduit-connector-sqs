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

package destination

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/conduitio-labs/conduit-connector-sqs/common"
	"github.com/conduitio-labs/conduit-connector-sqs/source"
	"github.com/conduitio-labs/conduit-connector-sqs/spec"
	testutils "github.com/conduitio-labs/conduit-connector-sqs/test"
	"github.com/conduitio/conduit-commons/opencdc"
	sdk "github.com/conduitio/conduit-connector-sdk"
	"github.com/matryer/is"
)

func allBytes() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func receiveAll(ctx context.Context, is *is.I, c *sqs.Client, url *string) []types.Message {
	is.Helper()
	var msgs []types.Message
	for i := 0; i < 3; i++ {
		out, err := c.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:              url,
			MaxNumberOfMessages:   10,
			MessageAttributeNames: []string{"All"},
		})
		is.NoErr(err)
		msgs = append(msgs, out.Messages...)
	}
	return msgs
}

// assertSameAttribute compares name, DataType and value byte for byte.
func assertSameAttribute(is *is.I, name string, want, got types.MessageAttributeValue) {
	is.Helper()
	is.Equal(aws.ToString(got.DataType), aws.ToString(want.DataType)) // DataType of name
	is.Equal(aws.ToString(got.StringValue), aws.ToString(want.StringValue))
	is.True((want.StringValue == nil) == (got.StringValue == nil))
	is.True(bytes.Equal(got.BinaryValue, want.BinaryValue))
	is.True((want.BinaryValue == nil) == (got.BinaryValue == nil))
	_ = name
}

func roundTrip(
	ctx context.Context, t *testing.T, is *is.I, in map[string]types.MessageAttributeValue,
) (out []types.Message, err error) {
	is.Helper()
	client, closeClient := testutils.NewSQSClient(ctx, is)
	t.Cleanup(closeClient)
	inQ := testutils.CreateTestQueue(ctx, t, is, client)
	outQ := testutils.CreateTestQueue(ctx, t, is, client)

	_, e := client.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl: inQ.URL, MessageBody: aws.String("body"), MessageAttributes: in,
	})
	is.NoErr(e)

	src, closeSrc := testutils.StartSource(ctx, is, source.NewSource(), inQ.Name)
	defer closeSrc()
	dst, closeDst := testutils.StartDestination(ctx, is, NewDestination(), outQ.Name)
	defer closeDst()

	rec, e := src.Read(ctx)
	is.NoErr(e)
	_, err = dst.Write(ctx, []opencdc.Record{rec})
	return receiveAll(ctx, is, client, outQ.URL), err
}

func TestSQSToSQS_AllAttributeTypesSurviveByteForByte(t *testing.T) {
	is := is.New(t)
	ctx := testutils.TestContext(t)

	in := map[string]types.MessageAttributeValue{
		"str":        {DataType: aws.String("String"), StringValue: aws.String("plain")},
		"str_utf8":   {DataType: aws.String("String"), StringValue: aws.String("h\u00e9llo \u2603 \u65e5\u672c\u8a9e \U0001F600")},
		"str_label":  {DataType: aws.String("String.label"), StringValue: aws.String("tagged")},
		"num":        {DataType: aws.String("Number"), StringValue: aws.String("42")},
		"num_big":    {DataType: aws.String("Number"), StringValue: aws.String("-123456789012345678901234567890.5")},
		"num_label":  {DataType: aws.String("Number.label"), StringValue: aws.String("3.14159")},
		"bin_all256": {DataType: aws.String("Binary"), BinaryValue: allBytes()},
		"bin_nonutf": {DataType: aws.String("Binary"), BinaryValue: []byte{0xff, 0xfe, 0xc3, 0x28, 0x00}},
		"bin_label":  {DataType: aws.String("Binary.label"), BinaryValue: []byte{0, 1, 2, 0xff}},
	}
	// 9 attributes: with opencdc.readAt added by the SDK the record needs 10, the SQS maximum.

	out, err := roundTrip(ctx, t, is, in)
	is.NoErr(err)
	is.Equal(len(out), 1)
	got := out[0].MessageAttributes

	var names []string
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	t.Logf("output attributes: %v", names)

	for name, want := range in {
		g, ok := got[name]
		is.True(ok) // attribute present
		assertSameAttribute(is, name, want, g)
		t.Logf("%-11s %-13s ok", name, aws.ToString(g.DataType))
	}
	for name, g := range got {
		if _, ok := in[name]; ok {
			continue
		}
		is.True(!strings.HasPrefix(name, common.DataTypeKeyPrefix))                         // no sqs.dataType.* on the output
		is.True(strings.HasPrefix(name, "opencdc.") || strings.HasPrefix(name, "conduit.")) // only system metadata is extra
		is.Equal(aws.ToString(g.DataType), "String")
	}
	// The destination has always written the whole OpenCDC record as the body.
	is.True(strings.Contains(aws.ToString(out[0].Body), `"after":"Ym9keQ=="`)) // base64 of "body"
}

func TestSQSToSQS_TenSourceAttributesFailClosed(t *testing.T) {
	// 10 source attributes plus the opencdc.readAt the SDK adds is 11 attributes,
	// over the SQS limit: the destination must fail closed, not drop an attribute.
	is := is.New(t)
	ctx := testutils.TestContext(t)

	in := map[string]types.MessageAttributeValue{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		in[n] = types.MessageAttributeValue{DataType: aws.String("Number"), StringValue: aws.String("1")}
	}
	out, err := roundTrip(ctx, t, is, in)
	var ae *AttributeError
	is.True(errors.As(err, &ae))
	is.Equal(ae.Code, ErrCodeTooManyMessageAttributes)
	is.Equal(len(out), 0) // nothing was written
}

func writeSetup(ctx context.Context, t *testing.T, is *is.I) (sdk.Destination, *sqs.Client, testutils.TestQueue) {
	is.Helper()
	client, closeClient := testutils.NewSQSClient(ctx, is)
	t.Cleanup(closeClient)
	q := testutils.CreateTestQueue(ctx, t, is, client)
	// batchSize 1 puts every record in its own SendMessageBatch, so a failure on
	// a later record would show up as earlier records already sent.
	cfg := testutils.DestinationConfig(q.Name)
	cfg["batchSize"] = "1"
	dst := NewDestination()
	is.NoErr(sdk.Util.ParseConfig(ctx, cfg, dst.Config(), spec.Spec().DestinationParams))
	is.NoErr(dst.Open(ctx))
	t.Cleanup(func() { is.NoErr(dst.Teardown(ctx)) })
	return dst, client, q
}

func rec(key string, meta opencdc.Metadata) opencdc.Record {
	// Built directly: the SDK helper would add opencdc.readAt to the metadata.
	return opencdc.Record{
		Position:  opencdc.Position(key),
		Operation: opencdc.OperationCreate,
		Metadata:  meta,
		Key:       opencdc.RawData(key),
		Payload:   opencdc.Change{After: opencdc.RawData("body-" + key)},
	}
}

func TestWrite_BadBase64WritesNothingAndReportsZero(t *testing.T) {
	is := is.New(t)
	ctx := testutils.TestContext(t)
	dst, client, q := writeSetup(ctx, t, is)

	good := rec("good", opencdc.Metadata{"k": "v"})
	bad := rec("bad", opencdc.Metadata{"b": "%%%not-base64", "sqs.dataType.b": "Binary"})
	n, err := dst.Write(ctx, []opencdc.Record{good, bad})

	var ae *AttributeError
	is.True(errors.As(err, &ae))
	is.Equal(ae.Code, ErrCodeInvalidBinaryAttribute)
	is.Equal(n, 0)                                       // no record is reported as written, so none is acked
	is.Equal(len(receiveAll(ctx, is, client, q.URL)), 0) // and the good record was not sent either
}

func TestWrite_AttributeLimit(t *testing.T) {
	meta := func(n int) opencdc.Metadata {
		m := opencdc.Metadata{}
		for i := 0; i < n; i++ {
			m[string(rune('a'+i))] = "1"
		}
		return m
	}

	t.Run("10 attributes are written", func(t *testing.T) {
		is := is.New(t)
		ctx := testutils.TestContext(t)
		dst, client, q := writeSetup(ctx, t, is)
		n, err := dst.Write(ctx, []opencdc.Record{rec("r", meta(10))})
		is.NoErr(err)
		is.Equal(n, 1)
		out := receiveAll(ctx, is, client, q.URL)
		is.Equal(len(out), 1)
		is.Equal(len(out[0].MessageAttributes), 10)
	})
	t.Run("11 attributes fail closed, nothing written", func(t *testing.T) {
		is := is.New(t)
		ctx := testutils.TestContext(t)
		dst, client, q := writeSetup(ctx, t, is)
		n, err := dst.Write(ctx, []opencdc.Record{rec("ok", meta(1)), rec("r", meta(11))})
		var ae *AttributeError
		is.True(errors.As(err, &ae))
		is.Equal(ae.Code, ErrCodeTooManyMessageAttributes)
		is.Equal(n, 0)
		is.Equal(len(receiveAll(ctx, is, client, q.URL)), 0)
	})
}
