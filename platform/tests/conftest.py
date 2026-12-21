"""Platform tests. Those that need Postgres or OpenSearch read ARGUS_TEST_PG_URL / ARGUS_TEST_OS_URL and are skipped
without them (CI's platform job starts both as services)."""
from __future__ import annotations

import os

import pytest

PG = os.environ.get("ARGUS_TEST_PG_URL", "")
OS = os.environ.get("ARGUS_TEST_OS_URL", "")
needs_pg = pytest.mark.skipif(not PG, reason="ARGUS_TEST_PG_URL not set")
needs_os = pytest.mark.skipif(not (PG and OS), reason="ARGUS_TEST_PG_URL and ARGUS_TEST_OS_URL not set")
