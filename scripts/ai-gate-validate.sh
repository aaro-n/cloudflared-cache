#!/bin/sh
# Strict validator for the AI compatibility gate output schema.
# Prints only the validated result on success; exits non-zero on any schema,
# type, value, or JSON error.
set -eu
if [ "$#" -ne 1 ] || [ ! -f "$1" ]; then
	exit 1
fi
jq -ers '
	if length != 1 then error("invalid gate output") else .[0] end
	| if type != "object" then error("invalid gate output") else . end
	| if (keys | sort) != ["evaluator", "inputs_digest", "reason", "result"] then error("invalid gate fields") else . end
	| if ((.result | type) != "string") or (.result != "PASS" and .result != "FAIL" and .result != "BLOCKER" and .result != "UNCERTAIN") then error("invalid result") else . end
	| if ((.reason | type) != "string") or ((.reason | length) == 0) or ((.reason | length) > 2000) or ((.reason | test("[[:cntrl:]]")) ) then error("invalid reason") else . end
	| if ((.evaluator | type) != "string") or ((.evaluator | length) == 0) or ((.evaluator | length) > 200) or ((.evaluator | test("[[:cntrl:]]")) ) then error("invalid evaluator") else . end
	| if ((.inputs_digest | type) != "string") or ((.inputs_digest | test("^sha256:[0-9a-f]{64}$")) | not) then error("invalid digest") else . end
	| .result
' "$1" 2>/dev/null
