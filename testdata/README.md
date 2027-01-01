# Test fixtures

Every HL7 message under `testdata/` comes from a sample message that its
maintainers publish as test data, or is derived from one by a mechanical step
described here. A new fixture needs an entry in this file with a link to its
source.

## Sources

| key | repository | pinned commit | licence |
| --- | --- | --- | --- |
| NIST | [`usnistgov/hit-iz-tool`][nist], the immunization conformance test tool of the U.S. National Institute of Standards and Technology | `0a08de2` | work of the U.S. Government |
| MS | [`microsoft/FHIR-Converter`][ms], sample data under `data/SampleData/Hl7v2/` | `058bb86` | MIT, see the root `NOTICE` |
| CDC | [`CDCgov/prime-public-health-data-infrastructure`][cdc], test assets of the intake pipeline | `38628a4` | CC0-1.0 |

## Copied from the source

The message content is the source's, unchanged. Three things differ from the
source file, none of them inside a segment:

- segments are separated by a carriage return (the sources use a line feed);
- the line break after the last segment is dropped;
- a leading UTF-8 byte-order mark, where the source file has one, is dropped.

| fixture | source file | message |
| --- | --- | --- |
| `corpus/vxu_v04.hl7` | NIST [`cf/message.txt`][nist-vxu] | VXU^V04, v2.5.1, control ID `NIST-IZ-001.00` |
| `corpus/rsp_k11.hl7` | NIST [`cf/testCases.json`][nist-rsp], the `content` of test case `RSP-Z32` | RSP^K11, v2.5.1 |
| `corpus/adt_a01.hl7` | MS [`ADT01-23.hl7`][ms-adt01-23] | ADT^A01, v2.3 |
| `corpus/oru_r01.hl7` | MS [`LAB-ORU-1.hl7`][ms-lab-oru-1] | ORU^R01, v2.5, ten OBX in two order groups |
| `corpus/oru_r01_v24.hl7` | MS [`ORU-R01-RMGEAD.hl7`][ms-oru-rmgead] | ORU^R01, v2.4, one OBX |
| `corpus/mdm_t02.hl7` | MS [`MDM-T02-03.hl7`][ms-mdm-t02-03] | MDM^T02, v2.3 |
| `corpus/batch.hl7` | CDC [`batchFileMultipleMessagesOneBad.hl7`][cdc-batch] | FHS/BHS envelope around five VXU^V04, v2.4; the third has a different PID-7 |

## Derived from a fixture above

Each of these is produced from one of the copied fixtures by the step listed,
and by nothing else.

| fixture | derived from | step |
| --- | --- | --- |
| `corpus/crlf_endings.hl7` | `corpus/rsp_k11.hl7` | every segment terminator is CRLF instead of CR |
| `corpus/nonstandard_delims.hl7` | `corpus/rsp_k11.hl7` | each of the five delimiter bytes is replaced throughout: `\|`→`#`, `^`→`*`, `~`→`+`, `\`→`!`, `&`→`%` (the source contains none of the replacement bytes) |
| `corpus/truncated.hl7` | `corpus/oru_r01_v24.hl7` | the first 455 of its 502 bytes, which ends inside OBX-3 |
| `mllp/vxu_v04.mllp` | `corpus/vxu_v04.hl7` | wrapped in one MLLP frame |
| `mllp/nonstandard_delims.mllp` | `corpus/nonstandard_delims.hl7` | wrapped in one MLLP frame |
| `mllp/single.mllp` | `corpus/oru_r01_v24.hl7` | a final CR is added, then wrapped in one MLLP frame |
| `mllp/two_frames.mllp` | `corpus/oru_r01_v24.hl7`, then MS [`ADT04-251.hl7`][ms-adt04-251] (ADT^A04, v2.3), copied as described above | each gets a final CR and its own MLLP frame, back to back |
| `mllp/two_frames_no_trailing_cr.mllp` | `mllp/two_frames.mllp` | the final CR of each framed message is removed |
| `mllp/leading_garbage.mllp` | `mllp/single.mllp` | preceded by the bytes `junk\x00\xff before` |
| `mllp/truncated.mllp` | `corpus/oru_r01_v24.hl7` | a start-of-block byte and the first 40 bytes, with no end-of-block |
| `diff/oru_value_change.hl7` | `corpus/oru_r01.hl7` | unchanged copy |
| `diff/oru_value_change_new.hl7` | `corpus/oru_r01.hl7` | PID-8 changed from `M` to `F` |
| `diff/oru_added_segment.hl7` | `corpus/oru_r01.hl7` | unchanged copy |
| `diff/oru_added_segment_new.hl7` | `corpus/oru_r01.hl7` | `NTE\|1\|\|ADDED` segment inserted after the PID segment |
| `diff/oru_removed_segment.hl7` | `corpus/oru_r01.hl7` | unchanged copy |
| `diff/oru_removed_segment_new.hl7` | `corpus/oru_r01.hl7` | the second SPM segment is deleted |
| `diff/rsp_moved_segment.hl7` | `corpus/rsp_k11.hl7` | unchanged copy |
| `diff/rsp_moved_segment_new.hl7` | `corpus/rsp_k11.hl7` | the NK1 segment is moved ahead of the PD1 segment |
| `diff/rsp_repetition_change.hl7` | `corpus/rsp_k11.hl7` | unchanged copy |
| `diff/rsp_repetition_change_new.hl7` | `corpus/rsp_k11.hl7` | PID-3 gains a third repetition, `~111^^^MYEHR^MR` |
| `diff/batch_five.hl7` | `corpus/batch.hl7` | unchanged copy |
| `diff/batch_four.hl7` | `corpus/batch.hl7` | the fifth (last) message is deleted; FHS/BHS/BTS/FTS are untouched |

The files under `diff/` are the `diff` subcommand's fixture pairs, each pair differing in
exactly the way its name says; the delimiter-only pair is the existing
`corpus/rsp_k11.hl7` / `corpus/nonstandard_delims.hl7`, which differ only at MSH-1/MSH-2.

An MLLP frame is `0x0B`, the message bytes, `0x1C 0x0D`. See
[`mllp/README.md`](mllp/README.md) for what each MLLP fixture is expected to
yield.

## Not HL7

| fixture | contents |
| --- | --- |
| `corpus/garbage.hl7` | a few lines of non-HL7 text, delimiter characters and invalid UTF-8; it has no message content to source |
| `mllp/empty_frame.mllp` | the three framing bytes and nothing else |

[nist]: https://github.com/usnistgov/hit-iz-tool
[nist-vxu]: https://github.com/usnistgov/hit-iz-tool/blob/0a08de211e42ba256a3c7cfd9afb6d15565ab3a7/hit-iz-web/src/main/webapp/resources/cf/message.txt
[nist-rsp]: https://github.com/usnistgov/hit-iz-tool/blob/0a08de211e42ba256a3c7cfd9afb6d15565ab3a7/hit-iz-web/src/main/webapp/resources/cf/testCases.json
[ms]: https://github.com/microsoft/FHIR-Converter
[ms-adt01-23]: https://github.com/microsoft/FHIR-Converter/blob/058bb8688bf1b9b6c9d8c8196bf20378f3ff7b0a/data/SampleData/Hl7v2/ADT01-23.hl7
[ms-lab-oru-1]: https://github.com/microsoft/FHIR-Converter/blob/058bb8688bf1b9b6c9d8c8196bf20378f3ff7b0a/data/SampleData/Hl7v2/LAB-ORU-1.hl7
[ms-oru-rmgead]: https://github.com/microsoft/FHIR-Converter/blob/058bb8688bf1b9b6c9d8c8196bf20378f3ff7b0a/data/SampleData/Hl7v2/ORU-R01-RMGEAD.hl7
[ms-mdm-t02-03]: https://github.com/microsoft/FHIR-Converter/blob/058bb8688bf1b9b6c9d8c8196bf20378f3ff7b0a/data/SampleData/Hl7v2/MDM-T02-03.hl7
[ms-adt04-251]: https://github.com/microsoft/FHIR-Converter/blob/058bb8688bf1b9b6c9d8c8196bf20378f3ff7b0a/data/SampleData/Hl7v2/ADT04-251.hl7
[cdc]: https://github.com/CDCgov/prime-public-health-data-infrastructure
[cdc-batch]: https://github.com/CDCgov/prime-public-health-data-infrastructure/blob/38628a42beb02acbb291463885fc546e5c02e71c/src/FunctionApps/python/tests/IntakePipeline/assets/batchFileMultipleMessagesOneBad.hl7
