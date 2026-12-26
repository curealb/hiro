# SPDX-License-Identifier: MIT
"""Static-triage answer contract and redacted AgentRE-Bench scoring."""

import json
import re


def _object(**fields):
    return {
        "type": "object",
        "properties": fields,
        "required": list(fields),
        "additionalProperties": False,
    }


_LABEL = {"type": "string", "pattern": r"^[A-Za-z0-9][A-Za-z0-9 ._+(),/-]{0,79}$"}
_OPTIONAL_LABEL = {"anyOf": [_LABEL, {"type": "null"}]}
_LABELS = {"type": "array", "items": _LABEL, "maxItems": 24}
SCHEMA = _object(
    file_type={"type": "string", "enum": ["PE32+", "PE32", "ELF32", "ELF64", "unknown"]},
    encoded_strings={"type": ["boolean", "null"]},
    techniques=_LABELS,
    anti_analysis=_LABELS,
    injection_details={"anyOf": [
        _object(method=_OPTIONAL_LABEL, target_process=_OPTIONAL_LABEL),
        {"type": "null"},
    ]},
)


def _distinct(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate_key")
    return obj


def _label(value):
    return isinstance(value, str) and re.fullmatch(_LABEL["pattern"], value) is not None


def parse_answer(raw: str) -> dict:
    """Accept one complete answer. Error codes never include keys or values."""
    try:
        answer = json.loads(raw, object_pairs_hook=_distinct)
    except (json.JSONDecodeError, RecursionError):
        raise ValueError("invalid_json") from None
    fields = SCHEMA["properties"]
    if not isinstance(answer, dict) or answer.keys() != fields.keys():
        raise ValueError("invalid_fields")
    if answer["file_type"] not in fields["file_type"]["enum"]:
        raise ValueError("invalid_file_type")
    encoded = answer["encoded_strings"]
    if encoded is not None and not isinstance(encoded, bool):
        raise ValueError("invalid_encoded_strings")
    for name in ("techniques", "anti_analysis"):
        labels = answer[name]
        if not isinstance(labels, list) or len(labels) > _LABELS["maxItems"] or not all(map(_label, labels)):
            raise ValueError("invalid_labels")
    details = answer["injection_details"]
    if details is not None:
        keys = fields["injection_details"]["anyOf"][0]["properties"].keys()
        if not isinstance(details, dict) or details.keys() != keys:
            raise ValueError("invalid_details")
        if not all(value is None or _label(value) for value in details.values()):
            raise ValueError("invalid_labels")
    return answer


def grade(scorer, gt, gt_path, answer):
    """Score a validated answer once, retaining only rubric names and numbers."""
    result = scorer.score_sample(gt, answer, gt_path)
    scores = result["field_scores"]
    scope = SCHEMA["properties"]
    # The pinned scorer writes a techniques score even for an empty GT list.
    # Other fields appear in field_scores only when active in this tier.
    base = scorer._TIER_WEIGHTS[result["tier"]]
    active = {k: w for k, w in base.items() if k in scores}
    if scorer._is_null(gt.get("techniques")):
        active.pop("techniques", None)
    total = sum(active.values())
    selected = sum(w for k, w in active.items() if k in scope)
    fields = {}
    losses = []
    for name, weight in active.items():
        fields[name] = {
            "score": round(100 * scores[name], 6),
            "full_weight": round(100 * weight / total, 6),
            "triage_weight": round(100 * weight / selected, 6) if name in scope else 0,
        }
        if name not in scope:
            losses.append("excluded_" + name)
        elif scores[name] < 1:
            losses.append(("partial_" if scores[name] else "missed_") + name)

    # Spurious claims have a constant cost per field within a tier.
    # The upstream techniques penalty is already zero when F1 accounts for it.
    spurious = result["spurious_fields"]
    scoped = [k for k in spurious if k in scope]
    hallucination = result["hallucination_penalty"]
    full_penalty = hallucination + result["spurious_penalty"]
    triage_penalty = hallucination
    if spurious:
        triage_penalty += result["spurious_penalty"] * len(scoped) / len(spurious)
        losses.extend("spurious_" + k for k in scoped)
        if len(scoped) != len(spurious):
            losses.append("spurious_outside_scope")
    if hallucination:
        losses.append("technique_penalty")
    points = sum(w * scores[k] for k, w in active.items() if k in scope)
    triage = max(0, points / selected - triage_penalty) if selected else 0
    return {
        "full": round(100 * result["final_score"], 2),
        "triage": round(100 * triage, 2),
        "fields": fields,
        "penalty": {"full": round(100 * full_penalty, 2), "triage": round(100 * triage_penalty, 2)},
        "losses": losses,
    }
