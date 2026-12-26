"""Reference execution-side gate for an application-owned business action."""

import json
from pathlib import Path
import subprocess
import tempfile
import time


class GateDenied(RuntimeError):
    """No current decision authorizes this exact action."""


def execute_with_run(cli, server, run_id, scene, change_set, execute):
    """Read a Run independently, then call execute once with the frozen payload.

    The application owns Run creation, assessment and provider authorization.
    Neither assessment output nor a cached Run is accepted as a decision source.
    Provider failures propagate: an uncertain send/refund must not be retried here.
    """
    if (any(not isinstance(value, str) or not value.strip()
            for value in (cli, server, run_id, scene))
            or run_id.startswith("-") or not isinstance(change_set, dict) or not change_set):
        raise GateDenied("An exact Run, Scene and nonempty changeSet are required")
    try:
        expected = json.dumps(change_set, sort_keys=True, allow_nan=False)
        payload = json.loads(expected)
    except (TypeError, ValueError):
        raise GateDenied("The changeSet must be a JSON object") from None
    try:
        with tempfile.TemporaryDirectory() as directory:
            file = Path(directory) / "change.json"
            file.write_text(expected, encoding="utf-8")
            response = subprocess.run(
                [cli, "--format", "json", "run", "verify", run_id, "--server", server,
                 "--scene", scene, "--change-set-file", str(file)],
                capture_output=True, encoding="utf-8", check=True, timeout=30,
            )
            run = json.loads(response.stdout)
    except (OSError, subprocess.SubprocessError, ValueError):
        raise GateDenied("The authoritative Run could not be verified") from None
    # The decision must still be fresh after the CLI returns.
    expires = run.get("decisionExpiresAt") if isinstance(run, dict) else None
    if type(expires) is not int or expires <= time.time():
        raise GateDenied("A current decision is required")
    return execute(payload)
