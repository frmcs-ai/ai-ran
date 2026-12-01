# nFAPI CONFIG.request captures

`config_req_body.legacy-oai-capture` is a preserved stock OAI VNF-to-PNF
wire capture. It predates the resolved-cell refactor: it omits beta-PSS and
contains only 20 slots of `slotConfig` instead of the SCF fixed 80-slot table.
It is historical interoperability evidence, not a current expected output.

Current CONFIG.request coverage is field- and TLV-based in
`../p5check_test.go`, including all 80 x 14 per-symbol directions.
