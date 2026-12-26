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


_MAX_LABEL_LENGTH = 80
_LABEL = {"type": "string", "pattern": rf"^[A-Za-z0-9][A-Za-z0-9 ._+(),/-]{{0,{_MAX_LABEL_LENGTH - 1}}}$"}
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


class _AnswerError(ValueError):
    """Keep the original exception message and a more specific, safe diagnostic."""

    def __init__(self, category, detail=None):
        super().__init__(category)
        self.detail = detail or category


def _distinct(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise _AnswerError("duplicate_key")
    return obj


def _check_fields(obj, fields, category, prefix=""):
    # Only names from the schema may appear in diagnostics.
    if not isinstance(obj, dict):
        raise _AnswerError(category, prefix + "expected_object")
    for name in fields:
        if name not in obj:
            raise _AnswerError(category, "missing_field." + prefix + name)
    if len(obj) != len(fields):
        raise _AnswerError(category, prefix + "extra_field")


def _check_label(value, field):
    if not isinstance(value, str):
        reason = "invalid_type"
    elif not value:
        reason = "empty"
    elif len(value) > _MAX_LABEL_LENGTH:
        reason = "too_long"
    elif re.fullmatch(_LABEL["pattern"], value) is None:
        reason = "invalid_characters"
    else:
        return
    raise _AnswerError("invalid_labels", field + "." + reason)


def parse_answer(raw: str) -> dict:
    """Accept one complete answer. Error codes never include keys or values."""
    try:
        answer = json.loads(raw, object_pairs_hook=_distinct)
    except (json.JSONDecodeError, RecursionError):
        raise _AnswerError("invalid_json") from None
    fields = SCHEMA["properties"]
    _check_fields(answer, fields, "invalid_fields")
    if not isinstance(answer["file_type"], str):
        raise _AnswerError("invalid_file_type", "file_type.invalid_type")
    if answer["file_type"] not in fields["file_type"]["enum"]:
        raise _AnswerError("invalid_file_type", "file_type.invalid_value")
    encoded = answer["encoded_strings"]
    if encoded is not None and not isinstance(encoded, bool):
        raise _AnswerError("invalid_encoded_strings", "encoded_strings.invalid_type")
    for name in ("techniques", "anti_analysis"):
        labels = answer[name]
        if not isinstance(labels, list):
            raise _AnswerError("invalid_labels", name + ".invalid_type")
        if len(labels) > _LABELS["maxItems"]:
            raise _AnswerError("invalid_labels", name + ".too_many_items")
        for label in labels:
            _check_label(label, name)
    details = answer["injection_details"]
    if details is not None:
        subfields = fields["injection_details"]["anyOf"][0]["properties"]
        _check_fields(details, subfields, "invalid_details", "injection_details.")
        for name in subfields:
            if details[name] is not None:
                _check_label(details[name], "injection_details." + name)
    return answer


def format_error(raw: str) -> str:
    """Return the first schema diagnostic, or an empty string on success."""
    try:
        parse_answer(raw)
    except _AnswerError as exc:
        return exc.detail
    except ValueError:
        # The JSON decoder may also reject oversized integer literals.
        return "invalid_json"
    return ""


def preserves_fields(raw: str, answer: dict) -> bool:
    """Check a correction against the first candidate without consulting the rubric.

    Only the second, strictly validated answer can be scored. An unambiguous
    original object is required, even when the first reply had Markdown around it.
    """
    try:
        text = raw.strip()
        if text.startswith("```") and text.endswith("```"):
            text = text.partition("\n")[2][:-3]
        original = json.loads(text, object_pairs_hook=_distinct)
    except (ValueError, RecursionError):
        return False
    if not isinstance(original, dict):
        return False

    def same_label(old, new):
        if old == new:
            return True
        if not isinstance(old, str) or not isinstance(new, str) or re.fullmatch(_LABEL["pattern"], old):
            return False
        # Allow unsupported ASCII separators to become spaces. Never strip
        # non-ASCII words, signs or other valid punctuation from the original.
        return old.isascii() and re.sub(r"[^A-Za-z0-9._+(),/-]+", " ", old).strip() == new

    if original.get("file_type", "unknown") != answer["file_type"]:
        return False
    encoded = original.get("encoded_strings")
    if isinstance(encoded, str) and encoded.lower() in ("true", "false", "null"):
        encoded = json.loads(encoded.lower())
    if encoded is not answer["encoded_strings"]:
        return False
    for key in ("techniques", "anti_analysis"):
        old = original.get(key, [])
        if isinstance(old, str):
            old = [old]
        new = answer[key]
        if (not isinstance(old, list) or len(old) != len(new)
                or not all(same_label(a, b) for a, b in zip(old, new))):
            return False
    old = original.get("injection_details")
    new = answer["injection_details"]
    if new is None:
        return old is None
    return isinstance(old, dict) and all(same_label(old.get(k), v) for k, v in new.items())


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
