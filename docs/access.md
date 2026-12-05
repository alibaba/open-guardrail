# Access and Run credentials

OpenGuardrail starts ready to use. Open the console or call the API/CLI directly;
there is no administrator account, password, login, session file or Project API Key.
The service automatically prepares the default workspace and project.

The console, Scene/Spec editing, bindings, Run creation and inspection, audit queries
and credential rotation are available to callers that can reach the service.
The default listener is `127.0.0.1:8080`. Use a trusted network or an authenticating
reverse proxy when sharing a deployment. Remote deployments still require the
configured HTTPS origin, exact Host/Origin checks and a trusted TLS proxy.
Browser mutations require `X-Guardrail-CSRF: 1`; the console and CLI send it automatically.

## Run Submission credentials

Creating a Run returns a credential bound to that Run. Only this credential can
submit its intermediate or final assessment. Management access does not bypass
the Run's credential, expiry, finalization, evidence or verdict checks.

```sh
umask 077
guardrail_credentials_dir=$(mktemp -d)
guardrailctl scene apply --key recovery --name Recovery   --spec ./examples/policies/recovery.yaml --publish
guardrailctl run create --scene recovery --change-set ./change-set.json   --submission-credential-file "$guardrail_credentials_dir/run.json"
guardrailctl run get run_EXAMPLE
guardrailctl run submit run_EXAMPLE --submission ./submission.json   --submission-credential-file "$guardrail_credentials_dir/run.json"
```

Credential files must be private regular files with mode `0600`. Store them outside
the checkout. A Run credential is accepted only by its Run's Submission endpoint.
For retries and rotation, see [Runs](runs.md#run-retry-and-credential-recovery).

## Trusted-operator mode

`trusted_operator_namespace` enables API-only operator handling. The service
uses the supplied operator ID directly; this setting does not verify identity
or prefix the ID. An integration must authenticate callers before passing their
IDs to the service. Resource administrators inherit management rights from
platform, workspace, project and Scene to Policy. Policy `maintainers` lists
only direct Policy administrators. Policy creation and binding writes no longer
require Scene administration. Integrations must authorize access to external
resources before calling endpoints that write bindings.

Binding writes (both independent binding endpoints and creating a Policy with an
initial resource binding) deliberately do not require Scene or Policy
administration. A binding chooses the Policy used by a Run for its resource;
removing one of several bindings used by a Run can make the remaining resource
set fail with a binding conflict. The service still requires a matching Scene,
an active Policy, and an eligible revision. Changing the Scene default Policy
and other Scene-level management still require Scene or ancestor administration.

The caller that exposes binding writes must authenticate the operator and
authorize both access to the external resource and the right to choose or
remove its guarding Policy. An application integration can grant this choice
to the application owner or platform administrator; selecting an online Policy
in the same Scene does not require Policy administration. Pinning a particular
revision can require Policy administration at that integration. Other
integrations must enforce their own resource and Policy selection authorization
before calling OpenGuardrail. The service does not verify an operator ID
supplied through `trusted_operator_namespace`, so direct access must be limited
to trusted callers.

There is no per-Scene quota for Policy creation. An unbound Policy does not
affect Run selection until a binding or Scene default refers to it. Because
binding writes can make a Policy effective for a resource, integrations should
apply their own admission, resource authorization, and rate limits where needed.
