# SPDX-License-Identifier: MIT
"""Offline scoring and redaction checks using synthetic inputs."""

import json
import unittest
from types import SimpleNamespace

if __package__:
    from .scoring import format_error, grade, parse_answer, preserves_fields
else:
    from scoring import format_error, grade, parse_answer, preserves_fields


ANSWER = dict(file_type="PE32+", encoded_strings=False, techniques=["test label"],
              anti_analysis=[], injection_details=None)


class ContractTest(unittest.TestCase):
    def test_correction_preserves_fields(self):
        wrapped = "```json\n" + json.dumps(ANSWER) + "\n```"
        self.assertTrue(preserves_fields(wrapped, ANSWER))
        for label in ("test label", ["test: label"]):
            self.assertTrue(preserves_fields(json.dumps(dict(ANSWER, techniques=label)), ANSWER))
        for label in (["test+label"], ["test", "label"], ["test = label", "extra"], ["没有 test label"]):
            self.assertFalse(preserves_fields(json.dumps(dict(ANSWER, techniques=label)), ANSWER))
        for bad in ["[]", "{", '{"extra":true,"extra":false}', json.dumps(dict(ANSWER, file_type="unknown"))]:
            self.assertFalse(preserves_fields(bad, ANSWER))
        details = dict(method="example", target_process=None)
        old = json.dumps(dict(ANSWER, injection_details={"method": "example"}))
        self.assertTrue(preserves_fields(old, dict(ANSWER, injection_details=details)))
        self.assertFalse(preserves_fields(old, ANSWER))

    def test_nullable_fields(self):
        other = dict(ANSWER, file_type="unknown", encoded_strings=None,
                     injection_details=dict(method="test", target_process=None))
        limits = dict(ANSWER, techniques=["x" * 80] * 24)
        for a in (ANSWER, other, limits):
            self.assertEqual(parse_answer(json.dumps(a)), a)
            self.assertEqual(format_error(json.dumps(a)), "")

    def test_reject_without_echo(self):
        raw = json.dumps(ANSWER)

        def change(**fields):
            return json.dumps(dict(ANSWER, **fields))

        invalid = [
            (raw + raw, "invalid_json", "invalid_json"),
            ("prefix " + raw, "invalid_json", "invalid_json"),
            (raw.replace("null", '{"method":"PRIVATE","method":null}'), "duplicate_key", "duplicate_key"),
            ('{"file_type":"PE32",' + raw[1:], "duplicate_key", "duplicate_key"),
            ('{"PRIVATE":0,"PRIVATE":1}', "duplicate_key", "duplicate_key"),
            (change(PRIVATE=True), "invalid_fields", "extra_field"),
            ("{}", "invalid_fields", "missing_field.file_type"),
            ("[]", "invalid_fields", "expected_object"),
            (change(file_type="Windows PE32+"), "invalid_file_type", "file_type.invalid_value"),
            (change(file_type=1), "invalid_file_type", "file_type.invalid_type"),
            (change(encoded_strings=0), "invalid_encoded_strings", "encoded_strings.invalid_type"),
            (change(anti_analysis=None), "invalid_labels", "anti_analysis.invalid_type"),
            (change(anti_analysis=[4]), "invalid_labels", "anti_analysis.invalid_type"),
            (change(anti_analysis=["PRIVATE"] * 25), "invalid_labels", "anti_analysis.too_many_items"),
            (change(techniques=["x" * 81]), "invalid_labels", "techniques.too_long"),
            (change(techniques=["PRIVATE\ntext"]), "invalid_labels", "techniques.invalid_characters"),
            (change(techniques=[""]), "invalid_labels", "techniques.empty"),
            (change(injection_details=[]), "invalid_details", "injection_details.expected_object"),
            (change(injection_details=dict(method=None)), "invalid_details",
             "missing_field.injection_details.target_process"),
            (change(injection_details=dict(method=None, target_process=None, PRIVATE=1)), "invalid_details",
             "injection_details.extra_field"),
            (change(injection_details=dict(method=None, target_process="PRIVATE!")), "invalid_labels",
             "injection_details.target_process.invalid_characters"),
        ]
        for text, category, detail in invalid:
            with self.subTest(detail=detail):
                with self.assertRaises(ValueError) as err:
                    parse_answer(text)
                self.assertEqual(str(err.exception), category)
                self.assertEqual(format_error(text), detail)


class ScoringTest(unittest.TestCase):
    def setUp(self):
        self.result = dict(tier="pe_injection", final_score=0.375,
                           field_scores=dict(file_type=1, techniques=0.5, c2_protocol=0),
                           spurious_fields=["injection_details", "decoded_c2"],
                           spurious_penalty=0.1, hallucination_penalty=0.025,
                           unmatched_techniques=["PRIVATE"])
        self.scorer = SimpleNamespace(
            score_sample=lambda gt, answer, path: self.result,
            _TIER_WEIGHTS={"pe_injection": dict(file_type=0.1, techniques=0.3, c2_protocol=0.1)},
            _is_null=lambda v: not v,
        )

    def test_two_rubrics_and_redaction(self):
        report = grade(self.scorer, {"techniques": ["PRIVATE"]}, "PRIVATE", ANSWER)
        self.assertEqual(report["full"], 37.5)
        self.assertEqual(report["triage"], 55)  # (0.1 + 0.3 * 0.5) / 0.4 - 0.075
        self.assertEqual(report["penalty"], {"full": 12.5, "triage": 7.5})
        self.assertEqual(report["fields"]["techniques"],
                         {"score": 50, "full_weight": 60, "triage_weight": 75})
        self.assertEqual(report["fields"]["c2_protocol"]["triage_weight"], 0)
        self.assertIn("partial_techniques", report["losses"])
        self.assertIn("spurious_injection_details", report["losses"])
        for secret in ("PRIVATE", "test label", "PE32+"):
            self.assertNotIn(secret, json.dumps(report))

    def test_missing_reference_and_zero_floor(self):
        self.result.update(final_score=0, field_scores={"techniques": 1, "file_type": 0})
        report = grade(self.scorer, {"techniques": []}, "", ANSWER)
        self.assertNotIn("techniques", report["fields"])
        self.assertEqual(report["triage"], 0)
        self.assertEqual(report["fields"]["file_type"]["triage_weight"], 100)
        self.result["field_scores"].pop("file_type")
        self.assertEqual(grade(self.scorer, {}, "", ANSWER)["triage"], 0)


if __name__ == "__main__":
    unittest.main()
