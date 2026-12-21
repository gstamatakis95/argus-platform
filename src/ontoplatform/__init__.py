"""ontoplatform: the production service around ontosvc. Imports core's public modules only (docs/24 section 3)."""
__version__ = "0.1.0"

from . import telemetry as _telemetry  # noqa: E402,F401  registers the platform's metrics in core's catalogue
