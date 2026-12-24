# The checks of HARNESS-5. Each target can run alone. They need PyYAML, jsonschema, bubblewrap, ansible-core, jq,
# shellcheck and the server and client of OpenSSH. The whole output of a check is in `.cache/<target>.log`.
PYTHON := python3 -I -B
FAST := check-specs check-apis check-plan check-knowledge check-core
# What the check scripts, the test extension and the contract of a call consist of.
TOOLS := Makefile scripts tests .agents/skills/parallel-work/scripts apis/core/interfaces apis/core/Conformance.yaml
BASE ?= refactoring

.PHONY: check focus verify $(FAST) check-shell check-protocol test-checks test-runbook test-mutations test-work

# The state of the tree, in a few seconds.
check: $(FAST) check-shell

$(FAST):
	@$(PYTHON) scripts/$@.py > .cache/$@.log 2>&1 && tail -n1 .cache/$@.log || { cat .cache/$@.log; exit 1; }

check-shell:
	@shellcheck -s bash scripts/functions.sh

# Once per landing: the checks, and the tests of the tools when one of them changed since BASE.
focus:
	@$(MAKE) --no-print-directory -j check
	@if git diff --quiet $(BASE) -- $(TOOLS); then echo "No tool changed since $(BASE)."; else $(MAKE) --no-print-directory tools; fi

# The full gate. The groups run one after another: a case of `check-protocol` has a deadline, and a full machine misses it.
verify:
	@$(MAKE) --no-print-directory -j check
	@$(MAKE) --no-print-directory tools
	@$(MAKE) --no-print-directory test-mutations

.PHONY: tools
tools:
	@$(MAKE) --no-print-directory -j check-protocol test-runbook test-work
	@$(MAKE) --no-print-directory test-checks

check-protocol test-checks:
	@$(PYTHON) scripts/$@.py > .cache/$@.log 2>&1 || { grep -v '^ok' .cache/$@.log; exit 1; }
	@tail -n1 .cache/$@.log

test-runbook:
	@$(PYTHON) tests/runbook/make-example.py --check
	@$(PYTHON) tests/runbook/quoting.py > /dev/null
	@$(PYTHON) tests/runbook/hard-case.py
	@$(PYTHON) tests/runbook/real-ssh.py
	@$(PYTHON) tests/runbook/follow-example.py > /dev/null
	@echo "the runbook of the example is current and can be followed"

test-mutations:
	@$(PYTHON) tests/runbook/mutate.py

test-work:
	@$(PYTHON) .agents/skills/parallel-work/scripts/test_work.py > .cache/$@.log 2>&1 && echo "the tests of work pass" || { cat .cache/$@.log; exit 1; }

$(FAST) check-protocol test-checks test-work: | .cache
.cache:
	@mkdir -p $@
