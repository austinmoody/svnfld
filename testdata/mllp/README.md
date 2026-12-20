# MLLP fixtures

Raw MLLP streams: `0x0B` start-of-block, message bytes, `0x1C 0x0D` end-of-block.
The message bytes inside every frame come from the published samples listed in
[`../README.md`](../README.md), which records how each file here is built. The
cases exercise the edge cases in the `hl7/mllp/transport` spec. Every file is fed through both `hl7.Ingest` and
`mllp.Reader`, which must agree on message content — except `truncated.mllp` and
`leading_garbage.mllp`, where `Ingest` (a finished buffer) keeps the truncated content
and the leading bytes while the `Reader` (a live stream) cannot.

| file | contents | expected |
| --- | --- | --- |
| `single.mllp` | one frame holding `corpus/oru_r01_v24.hl7` plus a final CR | one message |
| `two_frames.mllp` | two frames back to back: the v2.4 ORU, then an ADT^A04 | two messages |
| `two_frames_no_trailing_cr.mllp` | `two_frames.mllp` with the final CR of each framed message removed | two messages, identical in content to `two_frames.mllp` |
| `leading_garbage.mllp` | bytes (including NUL and 0xFF) before the first 0x0B | garbage discarded, one message |
| `truncated.mllp` | 0x0B and 40 bytes, no end-of-block | no message; unexpected EOF |
| `empty_frame.mllp` | 0x0B immediately followed by 0x1C 0x0D | one empty message |
| `vxu_v04.mllp` | `corpus/vxu_v04.hl7` framed | bytes identical to the corpus file |
| `nonstandard_delims.mllp` | `corpus/nonstandard_delims.hl7` framed | bytes identical to the corpus file |
