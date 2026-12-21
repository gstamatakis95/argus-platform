"""Interface I6 of docs/24: every ARGUS_* variable the platform reads is documented in docs/configuration.md."""
from __future__ import annotations

import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def test_every_setting_read_in_code_is_documented() -> None:
    used: set[str] = set()
    for f in (ROOT / "src").rglob("*.py"):
        used |= set(re.findall(r"""["'](ARGUS_[A-Z0-9_]+)["']""", f.read_text(encoding="utf-8")))
    doc = (ROOT / "docs" / "configuration.md").read_text(encoding="utf-8")
    missing = sorted(v for v in used if f"`{v}`" not in doc)
    assert not missing, f"undocumented settings: {missing}"
