# Conduit Connector for Amazon SQS

[Conduit](https://conduit.io) for [Amazon SQS](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/welcome.html).

## How to build?

Run `make build` to build the connector.

## Source

The source connector pulls data from the Amazon SQS Queue. As messages come in,
the source connector grabs a single message from the Amazon SQS Queue, formats
it for the destination connector as a new record, and sends it. The Message Body
of the SQS Message is formatted into a record's payload, and the Message
Attributes are passed as record metadata. After the record has been
acknowledged, the source connector deletes the message from the Amazon SQS
Queue.

### Message attributes

Each SQS message attribute becomes one metadata entry under the attribute's
name:

| SQS DataType                    | Metadata value                    | Extra metadata key           |
| ------------------------------- | --------------------------------- | ---------------------------- |
| `String`                        | the string value (unchanged)      | none                         |
| `String.<label>`                | the string value                  | `sqs.dataType.<name>`        |
| `Number`, `Number.<label>`      | the number as a string            | `sqs.dataType.<name>`        |
| `Binary`, `Binary.<label>`      | standard base64 of the bytes      | `sqs.dataType.<name>`        |

`sqs.dataType.<name>` holds the full DataType (for example `Binary.png`), so a
base64 value can be told from a text value. A plain `String` attribute produces
exactly the single entry it always did.

An attribute the connector cannot represent without loss (an unknown DataType,
a missing value, list values, or a name starting with `sqs.dataType.`) makes
the read fail with error code `sqs.unsupported_message_attribute`, naming the
attribute and the SQS message id. The message is not acknowledged or deleted:
SQS redelivers it after the visibility timeout, so the pipeline stops on it
until the producer is fixed or the message is deleted from the queue.

### Configuration

<!-- readmegen:source.parameters.yaml -->
```yaml
version: 2.2
pipelines:
  - id: example
    status: running
    connectors:
      - id: example
        plugin: "sqs"
        type: source
        settings:
          # The amazon access key id
          # Type: string
          # Required: yes
          aws.accessKeyId: ""
          # The sqs queue name
          # Type: string
          # Required: yes
          aws.queue: ""
          # The amazon sqs region
          # Type: string
          # Required: yes
          aws.region: ""
          # The amazon secret access key
          # Type: string
          # Required: yes
          aws.secretAccessKey: ""
          # The maximum number of messages to fetch from SQS in a single batch.
          # Type: int
          # Required: no
          aws.maxNumberOfMessages: "1"
          # The URL for AWS (internal use only).
          # Type: string
          # Required: no
          aws.url: ""
          # The duration (in seconds) that the received messages are hidden from
          # subsequent reads after being retrieved.
          # Type: int
          # Required: no
          aws.visibilityTimeout: "0"
          # The duration (in seconds) for which the call waits for a message to
          # arrive in the queue before returning.
          # Type: int
          # Required: no
          aws.waitTimeSeconds: "10"
          # Maximum delay before an incomplete batch is read from the source. 0
          # returns what is already queued without waiting.
          # Type: duration
          # Required: no
          sdk.batch.delay: "0s"
          # Maximum size of batch before it gets read from the source.
          # Type: int
          # Required: no
          sdk.batch.size: "0"
          # Specifies whether to use a schema context name. If set to false, no
          # schema context name will be used, and schemas will be saved with the
          # subject name specified in the connector (not safe because of name
          # conflicts).
          # Type: bool
          # Required: no
          sdk.schema.context.enabled: "true"
          # Schema context name to be used. Used as a prefix for all schema
          # subject names. If empty, defaults to the connector ID.
          # Type: string
          # Required: no
          sdk.schema.context.name: ""
          # Whether to extract and encode the record key with a schema.
          # Type: bool
          # Required: no
          sdk.schema.extract.key.enabled: "false"
          # The subject of the key schema. If the record metadata contains the
          # field "opencdc.collection" it is prepended to the subject name and
          # separated with a dot.
          # Type: string
          # Required: no
          sdk.schema.extract.key.subject: "key"
          # Whether to extract and encode the record payload with a schema.
          # Type: bool
          # Required: no
          sdk.schema.extract.payload.enabled: "false"
          # The subject of the payload schema. If the record metadata contains
          # the field "opencdc.collection" it is prepended to the subject name
          # and separated with a dot.
          # Type: string
          # Required: no
          sdk.schema.extract.payload.subject: "payload"
          # The type of the payload schema.
          # Type: string
          # Required: no
          sdk.schema.extract.type: "avro"
```
<!-- /readmegen:source.parameters.yaml -->

## Destination

The destination connector batches incoming records and pushes them to the Amazon
SQS Queue. The json encoding of the record is passed as the Message Body, and
the metadata of the record is passed as Message Attributes.

### Message attributes

This is the inverse of the source mapping above, so an SQS to SQS pipeline
delivers every attribute with its original name, DataType and value:

- A metadata key `<name>` with a companion key `sqs.dataType.<name>` is written
  as the attribute `<name>` with that DataType. `String`, `Number` and their
  `.<label>` forms carry the value as is. `Binary` and `Binary.<label>` carry
  the standard base64 (RFC 4648, with padding) of the bytes, which the
  destination decodes into the attribute's binary value.
- `sqs.dataType.*` keys are never sent as attributes.
- Every other metadata key, including records from sources other than SQS, is a
  `String` attribute, as it always was.

A record the destination cannot write without losing or changing data fails the
`Write` call before anything is sent, with nothing written or acknowledged, and
one of these error codes (each message names the metadata key and a fix):

| Error code                          | Cause                                                                                     |
| ----------------------------------- | ----------------------------------------------------------------------------------------- |
| `sqs.invalid_binary_attribute`      | the metadata value of a `Binary` attribute is not valid base64                            |
| `sqs.invalid_data_type`             | a `sqs.dataType.<name>` value is not `String`, `Number` or `Binary` (with an optional `.<label>`), or `<name>` is not in the metadata |
| `sqs.too_many_message_attributes`   | the record needs more than 10 attributes, the SQS maximum; `sqs.dataType.*` keys do not count |

The 10 attribute limit counts every metadata key that is sent, including the
keys Conduit adds. Inside Conduit, `opencdc.readAt` and
`conduit.source.connector.id` are also sent, so at most 8 of a message's own
attributes forward unchanged. A message with more than 8 attributes of its own
cannot be forwarded as is: drop keys with the `field.exclude` processor.

The source reports a message SQS returns without a MessageId, ReceiptHandle or
Body as `sqs.malformed_message`; the message is not deleted.

### Configuration

<!-- readmegen:destination.parameters.yaml -->
```yaml
version: 2.2
pipelines:
  - id: example
    status: running
    connectors:
      - id: example
        plugin: "sqs"
        type: destination
        settings:
          # The amazon access key id
          # Type: string
          # Required: yes
          aws.accessKeyId: ""
          # The amazon sqs region
          # Type: string
          # Required: yes
          aws.region: ""
          # The amazon secret access key
          # Type: string
          # Required: yes
          aws.secretAccessKey: ""
          # The length of time, in seconds, for which a specific message is
          # delayed
          # Type: int
          # Required: no
          aws.delayTime: "0"
          # The sqs queue name
          # Type: string
          # Required: no
          aws.queue: "{{ index .Metadata \"opencdc.collection\" }}"
          # The URL for AWS (internal use only).
          # Type: string
          # Required: no
          aws.url: ""
          # The amount of records written per batch
          # Type: int
          # Required: no
          batchSize: "10"
          # Maximum delay before an incomplete batch is written to the
          # destination.
          # Type: duration
          # Required: no
          sdk.batch.delay: "0"
          # Maximum size of batch before it gets written to the destination.
          # Type: int
          # Required: no
          sdk.batch.size: "0"
          # Allow bursts of at most X records (0 or less means that bursts are
          # not limited). Only takes effect if a rate limit per second is set.
          # Note that if `sdk.batch.size` is bigger than `sdk.rate.burst`, the
          # effective batch size will be equal to `sdk.rate.burst`.
          # Type: int
          # Required: no
          sdk.rate.burst: "0"
          # Maximum number of records written per second (0 means no rate
          # limit).
          # Type: float
          # Required: no
          sdk.rate.perSecond: "0"
          # The format of the output record. See the Conduit documentation for a
          # full list of supported formats
          # (https://conduitdata.io/docs/using/connectors/configuration-parameters/output-format).
          # Type: string
          # Required: no
          sdk.record.format: "opencdc/json"
          # Options to configure the chosen output record format. Options are
          # normally key=value pairs separated with comma (e.g.
          # opt1=val2,opt2=val2), except for the `template` record format, where
          # options are a Go template.
          # Type: string
          # Required: no
          sdk.record.format.options: ""
          # Whether to extract and decode the record key with a schema.
          # Type: bool
          # Required: no
          sdk.schema.extract.key.enabled: "true"
          # Whether to extract and decode the record payload with a schema.
          # Type: bool
          # Required: no
          sdk.schema.extract.payload.enabled: "true"
```
<!-- /readmegen:destination.parameters.yaml -->

## How to use FIFO queues with the connector

Two special metadata keys can be provided to the record to customize how messages are written to FIFO queues.

- `groupID`: It represents the [Amazon SQS message group ID](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/using-messagegroupid-property.html).
- `deduplicationID`: Use this to enforce [SQS exactly-once processing](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/FIFO-queues-exactly-once-processing.html)

There are no special requirements / parameters needed to read from a FIFO queue.
