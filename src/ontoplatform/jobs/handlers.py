"""The handlers the platform ships (entry-point group `ontoplatform.jobs`, name = job kind).

    upload   a file the browser put in S3: read it with core's file readers, store it as a source, run discovery
             and extraction in the job's scope (core's Uploads, the same path as a file dropped on the workbench,
             so the workbench's uploads list shows its progress).
"""
from __future__ import annotations

import tempfile
from typing import Any

from .worker import Context, Permanent


def upload(ctx: Context) -> dict[str, Any]:
    """Read one uploaded file from S3 and hand it to core. The job's payload: filename, content_type, size, by."""
    from ontosvc.lab.http.uploads import Uploads  # core's upload path (re-exported by its public HTTP package)

    job, p = ctx.job, ctx.job.payload
    if ctx.objects is None:
        raise RuntimeError("ARGUS_UPLOADS_BUCKET is not set on the worker")
    if not job.blob_key:
        raise Permanent("upload job without a blob_key")
    head = ctx.objects.head(job.blob_key)
    if head is None:
        raise Permanent("the uploaded object is gone from the bucket")
    data = ctx.objects.get(job.blob_key)
    with tempfile.TemporaryDirectory(prefix="argus-upload-") as spool:
        up = Uploads(ctx.service, spool=spool)
        up.gather_s = 0.0
        try:
            rec = up.accept(str(p.get("filename") or "file"), data, str(p.get("by") or ""), p.get("modified"))
        except (ValueError, OverflowError) as e:
            raise Permanent(str(e)) from e
        if not up.wait(timeout=max(60.0, ctx.settings.jobs_lease_s * 0.9)):
            raise TimeoutError("extraction did not finish within the lease")
        view = up.get(rec["id"])
    if view.get("status") == "failed":
        raise Permanent(str(view.get("error") or "extraction failed"))
    return {"upload_id": rec["id"], **{k: view.get(k) for k in ("status", "doc_id", "facts", "entities", "pending")}}
