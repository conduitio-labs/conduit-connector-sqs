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
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/conduitio-labs/conduit-connector-sqs/common"
	"github.com/conduitio/conduit-commons/opencdc"
)

const (
	// ErrCodeInvalidBinaryAttribute is the stable error code returned by Write
	// when the metadata of a Binary attribute is not valid standard base64.
	ErrCodeInvalidBinaryAttribute = "sqs.invalid_binary_attribute"

	// ErrCodeInvalidDataType is the stable error code returned by Write when an
	// "sqs.dataType.<name>" metadata key holds anything but String, Number or
	// Binary (optionally followed by ".<label>"), or names no other metadata key.
	ErrCodeInvalidDataType = "sqs.invalid_data_type"

	// ErrCodeTooManyMessageAttributes is the stable error code returned by Write
	// when a record would need more than MaxMessageAttributes attributes.
	ErrCodeTooManyMessageAttributes = "sqs.too_many_message_attributes"

	// MaxMessageAttributes is the number of message attributes SQS accepts on
	// one message.
	MaxMessageAttributes = 10
)

// AttributeError is returned by Write for a record whose metadata cannot be
// sent as SQS message attributes without losing or changing data. Nothing of
// the Write call is sent and no record is acknowledged.
type AttributeError struct {
	Code      string
	Attribute string
	Reason    string
	Fix       string
}

func (e *AttributeError) Error() string {
	attr := ""
	if e.Attribute != "" {
		attr = fmt.Sprintf(" for metadata key %q", e.Attribute)
	}
	return fmt.Sprintf("%s: cannot build sqs message attributes%s: %s; fix: %s; the record was not written",
		e.Code, attr, e.Reason, e.Fix)
}

// recordAttributes converts record metadata to SQS message attributes, the
// inverse of the source's attributesToMetadata.
//
//   - "sqs.dataType.<name>" keys are not attributes. They give the DataType of
//     the attribute <name>, which is written with that DataType: String and
//     Number (and "String.<label>", "Number.<label>") as StringValue, Binary
//     (and "Binary.<label>") as the base64-decoded BinaryValue.
//   - Every other key is a String attribute, exactly as before type keys existed.
//
// Anything that cannot be represented is an *AttributeError, never a silent
// coercion: a Binary value that is not base64, an unknown DataType, a type key
// that names no attribute, or more than MaxMessageAttributes attributes.
func recordAttributes(rec opencdc.Record) (map[string]types.MessageAttributeValue, error) {
	keys := make([]string, 0, len(rec.Metadata))
	for k := range rec.Metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic error reporting

	attrs := make(map[string]types.MessageAttributeValue, len(keys))
	for _, key := range keys {
		value := rec.Metadata[key]

		if strings.HasPrefix(key, common.DataTypeKeyPrefix) {
			name := strings.TrimPrefix(key, common.DataTypeKeyPrefix)
			if _, ok := rec.Metadata[name]; !ok {
				return nil, &AttributeError{
					Code: ErrCodeInvalidDataType, Attribute: key,
					Reason: fmt.Sprintf("it types the attribute %q, which is not in the record metadata", name),
					Fix:    "remove the key, or restore the metadata key it describes",
				}
			}
			continue
		}

		dataType, typed := rec.Metadata[common.DataTypeKeyPrefix+key]
		if !typed {
			attrs[key] = types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(value)}
			continue
		}

		base, _, _ := strings.Cut(dataType, ".")
		switch base {
		case "String", "Number":
			attrs[key] = types.MessageAttributeValue{DataType: aws.String(dataType), StringValue: aws.String(value)}
		case "Binary":
			b, err := base64.StdEncoding.DecodeString(value)
			if err != nil {
				return nil, &AttributeError{
					Code: ErrCodeInvalidBinaryAttribute, Attribute: key,
					Reason: fmt.Sprintf("%s%s is %q, so the value must be standard base64: %v", common.DataTypeKeyPrefix, key, dataType, err),
					Fix:    "set the metadata value to the standard base64 (RFC 4648, with padding) of the bytes, or remove the type key to send it as a String",
				}
			}
			attrs[key] = types.MessageAttributeValue{DataType: aws.String(dataType), BinaryValue: b}
		default:
			return nil, &AttributeError{
				Code: ErrCodeInvalidDataType, Attribute: common.DataTypeKeyPrefix + key,
				Reason: fmt.Sprintf("unknown DataType %q", dataType),
				Fix:    "use String, Number or Binary, optionally followed by \".<label>\", or remove the key",
			}
		}
	}

	if len(attrs) > MaxMessageAttributes {
		return nil, &AttributeError{
			Code:   ErrCodeTooManyMessageAttributes,
			Reason: fmt.Sprintf("the record needs %d message attributes and SQS allows at most %d", len(attrs), MaxMessageAttributes),
			Fix:    "remove metadata keys (for example with a processor such as field.exclude) until at most 10 remain; the sqs.dataType.* keys do not count",
		}
	}

	return attrs, nil
}
