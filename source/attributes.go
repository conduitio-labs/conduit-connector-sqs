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
	"encoding/base64"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/conduitio-labs/conduit-connector-sqs/common"
	"github.com/conduitio/conduit-commons/opencdc"
)

const (
	// ErrCodeUnsupportedMessageAttribute is the stable error code returned by
	// Read when a message attribute cannot be represented in record metadata
	// without losing or changing data.
	ErrCodeUnsupportedMessageAttribute = "sqs.unsupported_message_attribute"

	// ErrCodeMalformedMessage is the stable error code returned by Read when
	// SQS returns a message without MessageId, ReceiptHandle or Body.
	ErrCodeMalformedMessage = "sqs.malformed_message"

	// DataTypeKeyPrefix prefixes the metadata key that carries the SQS DataType
	// of an attribute that is not a plain String: "sqs.dataType.<attribute>".
	DataTypeKeyPrefix = common.DataTypeKeyPrefix
)

// UnsupportedMessageAttributeError is returned by Read for a message attribute
// that cannot be mapped to metadata. The message is not acknowledged, so SQS
// redelivers it once its visibility timeout expires.
type UnsupportedMessageAttributeError struct {
	Attribute string
	MessageID string
	Reason    string
}

func (e *UnsupportedMessageAttributeError) Error() string {
	return fmt.Sprintf(
		"%s: message attribute %q of sqs message %q cannot be converted to record metadata: %s; "+
			"fix: change the producer to send String, Number or Binary attributes with a value, "+
			"or delete the message from the queue; the message was not deleted and will be redelivered",
		ErrCodeUnsupportedMessageAttribute, e.Attribute, e.MessageID, e.Reason,
	)
}

// attributesToMetadata converts SQS message attributes to record metadata.
//
//   - String and Number (and their custom forms "String.<label>" and
//     "Number.<label>"): metadata[name] = StringValue, the same key and value
//     existing pipelines saw for String attributes.
//   - Binary and "Binary.<label>": metadata[name] = standard base64 of
//     BinaryValue, which is lossless.
//
// Every attribute whose DataType is not plain "String" also gets
// metadata["sqs.dataType.<name>"] = DataType so a base64 string can be told
// from a text string and the custom label is kept. Attribute names that start
// with "sqs.dataType." are rejected, so a type key can never collide with a
// user attribute. A plain String attribute
// produces exactly one entry, as before.
//
// Anything else (unknown DataType, missing value, list values, a key that would
// collide with a type key) is an *UnsupportedMessageAttributeError: no
// attribute is ever dropped or coerced silently.
func attributesToMetadata(messageID string, attrs map[string]types.MessageAttributeValue) (opencdc.Metadata, error) {
	names := make([]string, 0, len(attrs))
	for name := range attrs {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic error reporting

	fail := func(name, format string, args ...any) error {
		return &UnsupportedMessageAttributeError{Attribute: name, MessageID: messageID, Reason: fmt.Sprintf(format, args...)}
	}

	mt := make(opencdc.Metadata, len(attrs))
	for _, name := range names {
		attr := attrs[name]
		if strings.HasPrefix(name, DataTypeKeyPrefix) {
			return nil, fail(name, "the name uses the reserved prefix %q", DataTypeKeyPrefix)
		}
		if len(attr.StringListValues) > 0 || len(attr.BinaryListValues) > 0 {
			return nil, fail(name, "list values are reserved by SQS and not supported")
		}
		if attr.DataType == nil {
			return nil, fail(name, "the attribute has no DataType")
		}
		dataType := *attr.DataType

		base, _, _ := strings.Cut(dataType, ".")
		switch base {
		case "String", "Number":
			if attr.StringValue == nil {
				return nil, fail(name, "DataType %q has no StringValue", dataType)
			}
			mt[name] = *attr.StringValue
		case "Binary":
			if attr.BinaryValue == nil {
				return nil, fail(name, "DataType %q has no BinaryValue", dataType)
			}
			mt[name] = base64.StdEncoding.EncodeToString(attr.BinaryValue)
		default:
			return nil, fail(name, "unknown DataType %q", dataType)
		}

		if dataType != "String" {
			mt[DataTypeKeyPrefix+name] = dataType
		}
	}

	return mt, nil
}
