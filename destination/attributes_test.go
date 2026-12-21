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
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/conduitio-labs/conduit-connector-sqs/common"
	"github.com/conduitio/conduit-commons/opencdc"
	"github.com/matryer/is"
)

func recWithMeta(m opencdc.Metadata) opencdc.Record { return opencdc.Record{Metadata: m} }

func TestRecordAttributes_Restore(t *testing.T) {
	raw := []byte{0x00, 0x01, 0x02, 0xff, 0xfe}
	b64 := base64.StdEncoding.EncodeToString(raw)

	tests := []struct {
		name string
		meta opencdc.Metadata
		want map[string]types.MessageAttributeValue
	}{
		{
			"plain string, no type key (other sources)",
			opencdc.Metadata{"a": "x", "groupID": "g"},
			map[string]types.MessageAttributeValue{
				"a":       {DataType: aws.String("String"), StringValue: aws.String("x")},
				"groupID": {DataType: aws.String("String"), StringValue: aws.String("g")},
			},
		},
		{
			"number",
			opencdc.Metadata{"n": "42", "sqs.dataType.n": "Number"},
			map[string]types.MessageAttributeValue{"n": {DataType: aws.String("Number"), StringValue: aws.String("42")}},
		},
		{
			"custom string",
			opencdc.Metadata{"s": "v", "sqs.dataType.s": "String.label"},
			map[string]types.MessageAttributeValue{"s": {DataType: aws.String("String.label"), StringValue: aws.String("v")}},
		},
		{
			"custom number",
			opencdc.Metadata{"n": "1", "sqs.dataType.n": "Number.int"},
			map[string]types.MessageAttributeValue{"n": {DataType: aws.String("Number.int"), StringValue: aws.String("1")}},
		},
		{
			"binary",
			opencdc.Metadata{"b": b64, "sqs.dataType.b": "Binary"},
			map[string]types.MessageAttributeValue{"b": {DataType: aws.String("Binary"), BinaryValue: raw}},
		},
		{
			"custom binary",
			opencdc.Metadata{"b": b64, "sqs.dataType.b": "Binary.png"},
			map[string]types.MessageAttributeValue{"b": {DataType: aws.String("Binary.png"), BinaryValue: raw}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			got, err := recordAttributes(recWithMeta(tc.meta))
			is.NoErr(err)
			is.Equal(got, tc.want)
			for k := range got {
				is.True(!strings.HasPrefix(k, common.DataTypeKeyPrefix)) // no type key is sent as an attribute
			}
		})
	}
}

func TestRecordAttributes_Errors(t *testing.T) {
	tests := []struct {
		name string
		meta opencdc.Metadata
		code string
		in   string
	}{
		{"bad base64", opencdc.Metadata{"b": "not base64!", "sqs.dataType.b": "Binary"}, ErrCodeInvalidBinaryAttribute, "\"b\""},
		{"unpadded base64", opencdc.Metadata{"b": "AAEC/w", "sqs.dataType.b": "Binary.x"}, ErrCodeInvalidBinaryAttribute, "\"b\""},
		{"unknown type", opencdc.Metadata{"b": "x", "sqs.dataType.b": "Blob"}, ErrCodeInvalidDataType, "sqs.dataType.b"},
		{"wrong case type", opencdc.Metadata{"b": "x", "sqs.dataType.b": "binary"}, ErrCodeInvalidDataType, "sqs.dataType.b"},
		{"orphan type key", opencdc.Metadata{"sqs.dataType.gone": "Binary"}, ErrCodeInvalidDataType, "sqs.dataType.gone"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			attrs, err := recordAttributes(recWithMeta(tc.meta))
			is.True(err != nil)
			is.Equal(attrs, nil)
			is.True(strings.Contains(err.Error(), tc.code))
			is.True(strings.Contains(err.Error(), tc.in))
			is.True(strings.Contains(err.Error(), "fix:"))
		})
	}
}

func TestRecordAttributes_Limit(t *testing.T) {
	build := func(n int, typed bool) opencdc.Metadata {
		m := opencdc.Metadata{}
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("k%02d", i)] = "1"
			if typed {
				m[common.DataTypeKeyPrefix+fmt.Sprintf("k%02d", i)] = "Number"
			}
		}
		return m
	}

	t.Run("exactly 10 passes", func(t *testing.T) {
		is := is.New(t)
		attrs, err := recordAttributes(recWithMeta(build(10, false)))
		is.NoErr(err)
		is.Equal(len(attrs), 10)
	})
	t.Run("10 typed attributes pass: type keys do not count", func(t *testing.T) {
		is := is.New(t)
		attrs, err := recordAttributes(recWithMeta(build(10, true))) // 20 metadata keys
		is.NoErr(err)
		is.Equal(len(attrs), 10)
	})
	t.Run("11 fails with a code, the count and the limit", func(t *testing.T) {
		is := is.New(t)
		attrs, err := recordAttributes(recWithMeta(build(11, true)))
		is.Equal(attrs, nil)
		is.True(err != nil)
		msg := err.Error()
		is.True(strings.Contains(msg, ErrCodeTooManyMessageAttributes))
		is.True(strings.Contains(msg, "11"))
		is.True(strings.Contains(msg, "10"))
		is.True(strings.Contains(msg, "fix:"))
	})
}
