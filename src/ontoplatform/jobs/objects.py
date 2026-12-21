"""Where uploaded bytes live: an S3 bucket (MinIO or SeaweedFS locally), one prefix per tenant and namespace.

    tenants/<tenant>/<namespace>/uploads/<job id>/<file name>

The browser uploads straight to S3 with a presigned POST, whose policy pins the key, the content type and the size
range, so the API never carries the bytes and S3 refuses anything else. Bucket, CORS, encryption and lifecycle are in
deploy/terraform/aws/uploads.tf. Credentials come from the task role (ECS) or the default chain; nothing is configured
here but the bucket and, locally, AWS_ENDPOINT_URL.
"""
from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Any, Protocol

SAFE = re.compile(r"[^A-Za-z0-9._ -]+")


def object_key(tenant: str, namespace: str, job_id: int, filename: str) -> str:
    """The key of an upload. Tenant and namespace are already checked names (ontosvc.scope); the file name is cleaned."""
    name = SAFE.sub("_", filename.rsplit("/", 1)[-1].rsplit("\\", 1)[-1]).strip(" .")[:200] or "file"
    return f"tenants/{tenant}/{namespace}/uploads/{job_id}/{name}"


@dataclass(frozen=True)
class Head:
    size: int
    content_type: str


class Objects(Protocol):
    """What the API and the upload handler need from object storage (S3 in production, a dict in tests)."""

    def presign_post(self, key: str, content_type: str, max_bytes: int, expires_s: int) -> dict[str, Any]: ...

    def head(self, key: str) -> Head | None: ...

    def get(self, key: str) -> bytes: ...

    def delete(self, key: str) -> None: ...


class S3Objects:
    """boto3 against one bucket."""

    def __init__(self, bucket: str, client: Any = None):
        if not bucket:
            raise ValueError("ARGUS_UPLOADS_BUCKET is not set")
        if client is None:
            import boto3
            from botocore.config import Config

            client = boto3.client("s3", config=Config(signature_version="s3v4", s3={"addressing_style": "path"}))
        self.bucket, self.s3 = bucket, client

    def presign_post(self, key: str, content_type: str, max_bytes: int, expires_s: int) -> dict[str, Any]:
        return dict(self.s3.generate_presigned_post(
            self.bucket, key, Fields={"Content-Type": content_type},
            Conditions=[{"Content-Type": content_type}, ["content-length-range", 1, max_bytes]], ExpiresIn=expires_s))

    def head(self, key: str) -> Head | None:
        from botocore.exceptions import ClientError

        try:
            r = self.s3.head_object(Bucket=self.bucket, Key=key)
        except ClientError as e:
            if e.response.get("Error", {}).get("Code") in ("404", "NoSuchKey", "NotFound"):
                return None
            raise
        return Head(int(r["ContentLength"]), str(r.get("ContentType") or ""))

    def get(self, key: str) -> bytes:
        return bytes(self.s3.get_object(Bucket=self.bucket, Key=key)["Body"].read())

    def delete(self, key: str) -> None:
        self.s3.delete_object(Bucket=self.bucket, Key=key)


class MemoryObjects:
    """Tests and `ARGUS_UPLOADS_BUCKET=memory`: a dict; `put` stands in for the browser's POST to S3."""

    def __init__(self) -> None:
        self.data: dict[str, tuple[bytes, str]] = {}
        self.policies: dict[str, tuple[str, int]] = {}

    def presign_post(self, key: str, content_type: str, max_bytes: int, expires_s: int) -> dict[str, Any]:
        self.policies[key] = (content_type, max_bytes)
        return {"url": "memory://uploads", "fields": {"key": key, "Content-Type": content_type}}

    def put(self, key: str, data: bytes, content_type: str) -> None:
        """What S3 does with a presigned POST: refuse a key, type or size the policy did not sign."""
        want, max_bytes = self.policies[key]
        if content_type != want or not 1 <= len(data) <= max_bytes:
            raise PermissionError("policy condition failed")
        self.data[key] = (data, content_type)

    def head(self, key: str) -> Head | None:
        v = self.data.get(key)
        return Head(len(v[0]), v[1]) if v else None

    def get(self, key: str) -> bytes:
        return self.data[key][0]

    def delete(self, key: str) -> None:
        self.data.pop(key, None)


def from_settings(bucket: str) -> Objects:
    return MemoryObjects() if bucket == "memory" else S3Objects(bucket)
