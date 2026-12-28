"""Business-action gate contracts; no server or external provider is called."""

import json
from pathlib import Path
import subprocess
import unittest
from unittest import mock

from integrations.business_actions import gate


class BusinessActionGateTest(unittest.TestCase):
    def setUp(self):
        self.payload = {"tool": "send_email", "arguments": {
            "to": "student@example.test", "body": "Course material is ready.",
            "idempotencyKey": "delivery-42",
        }}
        self.run = {"id": "run_test", "sceneKey": "outbound-comms",
                    "changeSet": self.payload, "status": "FINISHED", "result": "PASS",
                    "decision": "ALLOW", "decisionExpiresAt": 2000}
        self.execute = mock.Mock(return_value={"providerId": "message-42"})

    def invoke(self, side_effect=None):
        def read_run(argv, **kwargs):
            self.assertEqual(json.loads(Path(argv[-1]).read_text()), self.payload)
            return subprocess.CompletedProcess(argv, 0, json.dumps(self.run), "")

        with mock.patch.object(gate.subprocess, "run", side_effect=side_effect or read_run) as command:
            with mock.patch.object(gate.time, "time", return_value=1000):
                result = gate.execute_with_run("guardrailctl", "https://guardrail.example.test",
                                               "run_test", "outbound-comms", self.payload,
                                               self.execute)
        return result, command

    def test_invalid_command_arguments_are_denied_before_read(self):
        for index in range(4):
            for value in (None, "", "  ", 42):
                args = ["guardrailctl", "https://guardrail.example.test",
                        "run_test", "outbound-comms", self.payload, self.execute]
                args[index] = value
                with self.subTest(index=index, value=value):
                    with mock.patch.object(gate.subprocess, "run") as command:
                        with self.assertRaises(gate.GateDenied):
                            gate.execute_with_run(*args)
                        command.assert_not_called()
        self.execute.assert_not_called()

    def test_current_allow_executes_exact_action_once(self):
        result, command = self.invoke()
        self.assertEqual(result, {"providerId": "message-42"})
        self.execute.assert_called_once_with(self.payload)
        self.assertIsNot(self.execute.call_args.args[0], self.payload)
        command.assert_called_once_with(
            ["guardrailctl", "--format", "json", "run", "verify", "run_test", "--server",
             "https://guardrail.example.test", "--scene", "outbound-comms", "--change-set-file", mock.ANY],
            capture_output=True, encoding="utf-8", check=True, timeout=30,
        )
        self.assertFalse(Path(command.call_args.args[0][-1]).exists())

    def test_malformed_or_stale_verify_output_is_denied(self):
        for run in ([self.run], None, {}, *({**self.run, "decisionExpiresAt": value}
                                            for value in (None, "2000", True, 999, 1000, 2000.0))):
            with self.subTest(run=run):
                response = subprocess.CompletedProcess([], 0, json.dumps(run), "")
                with mock.patch.object(gate.subprocess, "run", return_value=response):
                    with mock.patch.object(gate.time, "time", return_value=1000):
                        with self.assertRaises(gate.GateDenied):
                            gate.execute_with_run("guardrailctl", "https://guardrail.example.test",
                                                  "run_test", "outbound-comms", self.payload, self.execute)
        self.execute.assert_not_called()

    def test_unavailable_or_invalid_cli_does_not_execute(self):
        for error in (OSError("missing CLI"), subprocess.TimeoutExpired("guardrailctl", 30),
                      subprocess.CalledProcessError(5, "guardrailctl")):
            with self.subTest(error=error):
                with self.assertRaises(gate.GateDenied):
                    self.invoke(side_effect=error)
        for output in ("id  run_test\ndecision  ALLOW\n", "not JSON", ""):
            response = subprocess.CompletedProcess([], 0, output, "")
            with mock.patch.object(gate.subprocess, "run", return_value=response):
                with self.assertRaises(gate.GateDenied):
                    gate.execute_with_run("guardrailctl", "https://guardrail.example.test",
                                          "run_test", "outbound-comms", self.payload, self.execute)
        self.execute.assert_not_called()

    def test_decision_must_still_be_current_after_cli_read(self):
        response = subprocess.CompletedProcess([], 0, json.dumps(self.run), "")
        with mock.patch.object(gate.subprocess, "run", return_value=response):
            with mock.patch.object(gate.time, "time", return_value=2000):
                with self.assertRaises(gate.GateDenied):
                    gate.execute_with_run("guardrailctl", "https://guardrail.example.test",
                                          "run_test", "outbound-comms", self.payload, self.execute)
        self.execute.assert_not_called()

    def test_provider_errors_propagate_without_retry(self):
        self.execute.side_effect = TimeoutError("provider outcome unknown")
        with self.assertRaises(TimeoutError):
            self.invoke()
        self.execute.assert_called_once()

    def test_payload_is_frozen_before_reading_the_run(self):
        original = json.loads(json.dumps(self.payload))

        def read(*args, **kwargs):
            self.payload["arguments"]["to"] = "other@example.test"
            return subprocess.CompletedProcess([], 0, json.dumps({**self.run, "changeSet": original}), "")

        self.invoke(side_effect=read)
        self.execute.assert_called_once_with(original)


if __name__ == "__main__":
    unittest.main()
