package ctlcmd

import specdomain "github.com/alibaba/open-guardrail/internal/domain/spec"

const sceneResponseLimit = 512 * 1024

// SpecResponseLimit covers a YAML document (up to six JSON bytes per
// input byte) and the surrounding scene, draft or revision metadata.
const SpecResponseLimit = 6*specdomain.MaxYAMLBytes + sceneResponseLimit
