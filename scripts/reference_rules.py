"""Parse caller-supplied reference rules without choosing a policy file."""


def parse_reference_rules(path):
    rules = []
    for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        kind, separator, value = line.partition(":")
        value = value.strip()
        if (not separator or kind not in ("word", "exact", "prefix", "domain") or not value
                or any(ord(char) < 32 for char in value)):
            raise ValueError(f"invalid reference rule at line {number}")
        rules.append((number, kind, value))
    if not rules:
        raise ValueError("reference rules are empty")
    return rules
