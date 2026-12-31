"""Reconcile one durable write attempt for the protected reuse status."""

from dataclasses import dataclass
from enum import Enum
import hashlib
import http.client
import json
import re

import reuse_event as controller
import reuse_policy_review as policy
from reuse_status_reconcile import CERTIFICATE


class Disposition(Enum):
    READY = "ready"
    APPLIED = "applied"
    OBSOLETE = "obsolete"
    NOT_SENT = "not-sent"
    QUARANTINED = "quarantined"


@dataclass(frozen=True)
class StatusPlan:
    """The expected previous status and intended replacement for one locked write."""

    repository: str
    head: str
    expected_status_id: int | None
    publisher_run: int
    publisher_attempt: int
    intent_id: str
    state: str
    description: str

    def __post_init__(self):
        controller.repository_name(self.repository)
        policy.immutable_sha(self.head)
        controller.number(self.publisher_run)
        controller.number(self.publisher_attempt)
        if self.expected_status_id is not None:
            controller.number(self.expected_status_id)
        if not re.fullmatch(r"[a-f0-9]{64}", self.intent_id):
            raise controller.EventError("Status plan requires a stable intent identifier")
        if self.state not in ("pending", "failure", "success") or not 0 < len(self.description) <= 140:
            raise controller.EventError("Malformed status plan state or description")
        if self.state == "success" and not (controller.CERTIFICATION.fullmatch(self.description)
                                             or CERTIFICATE.fullmatch(self.description)):
            raise controller.EventError("Successful status plan must certify an exact revision pair")

    @property
    def target_url(self):
        operation = json.dumps([self.publisher_attempt, self.head, self.expected_status_id, self.intent_id,
                                self.state, self.description], ensure_ascii=True, separators=(",", ":"))
        digest = hashlib.sha256(operation.encode()).hexdigest()
        return f"https://github.com/{self.repository}/actions/runs/{self.publisher_run}#reuse-status-{digest}"

    def parameters(self):
        return {"state": self.state, "description": self.description, "context": controller.CONTEXT,
                "target_url": self.target_url}


def reconcile(plan, statuses, *, write_may_have_started):
    """Use a complete authenticated status history in newest-first order."""
    current_status_id = None
    result_confirmed = False
    for row in statuses:
        if row["context"].casefold() != controller.CONTEXT:
            continue
        row_id = controller.number(row["id"])
        if current_status_id is None:
            current_status_id = row_id
        if row.get("target_url") == plan.target_url:
            if row["state"] != plan.state or row.get("description") != plan.description:
                raise controller.EventError("Status history conflicts with the protected operation")
            result_confirmed = True
    if result_confirmed:
        return Disposition.APPLIED
    # A missing history row cannot exclude an unfinished GitHub request. Keep
    # this pending operation quarantined before accepting a later certification.
    if write_may_have_started:
        return Disposition.QUARANTINED
    if current_status_id != plan.expected_status_id:
        return Disposition.OBSOLETE
    return Disposition.READY


def write_planned_status(api, plan, *, write_may_have_started, still_authorized):
    """Consume a validated durable plan while holding the protected writer group."""
    prefix = f"/repos/{plan.repository}"
    try:
        history = api.pages(f"{prefix}/commits/{plan.head}/statuses")
        disposition = reconcile(plan, history, write_may_have_started=write_may_have_started)
        if disposition is not Disposition.READY:
            return disposition
        if not still_authorized(plan):
            return Disposition.OBSOLETE
        # GitHub documents the maximum number of statuses per SHA and context.
        # Known capacity is a pre-send result. HTTP failures after sending are not.
        if sum(row["context"].casefold() == controller.CONTEXT for row in history) >= 1000:
            return Disposition.NOT_SENT
    except (OSError, KeyError, TypeError, ValueError, http.client.HTTPException):
        return Disposition.QUARANTINED if write_may_have_started else Disposition.NOT_SENT
    try:
        written = api.request(f"{prefix}/statuses/{plan.head}", plan.parameters())
        controller.number(written["id"])
        if not all(written[key] == value for key, value in plan.parameters().items()):
            return Disposition.QUARANTINED
    except (OSError, KeyError, TypeError, ValueError, http.client.HTTPException):
        return Disposition.QUARANTINED
    return Disposition.APPLIED
