# SPDX-License-Identifier: MIT
"""Offline scoring and redaction checks using synthetic inputs."""

import json
import unittest
from types import SimpleNamespace

if __package__:
    from .scoring import grade, parse_answer
else:
    from scoring import grade, parse_answer


ANSWER = dict(file_type="PE32+", encoded_strings=False, techniques=["test label"],
              anti_analysis=[], injection_details=None)


class ContractTest(unittest.TestCase):
    def test_nullable_fields(self):
        other = dict(ANSWER, file_type="unknown", encoded_strings=None,
                     injection_details=dict(method="test", target_process=None))
        for a in (ANSWER, other):
            self.assertEqual(parse_answer(json.dumps(a)), a)

    def test_reject_without_echo(self):
        raw = json.dumps(ANSWER)
        invalid = [
            raw + raw, "prefix " + raw, raw.replace("null", '{"method":"PRIVATE","method":null}'),
            raw.replace("null", '{"method":null,"target_process":null,"extra":1}'),
            raw.replace("null", '{"method":null}'), raw.replace('"PE32+"', '"Windows PE32+"'),
            raw.replace("false", "0"), raw.replace("[]", "null"), raw.replace("[]", "[4]"),
            raw.replace("[]", json.dumps(["PRIVATE"] * 25)), raw.replace("test label", "x" * 81),
            raw.replace("test label", "PRIVATE\\ntext"), raw.replace("test label", ""),
            '{"PRIVATE":true,' + raw[1:], '{"file_type":"PE32",' + raw[1:], "{}", "[]",
        ]
        for index, text in enumerate(invalid):
            with self.subTest(index=index), self.assertRaises(ValueError) as err:
                parse_answer(text)
            self.assertNotIn("PRIVATE", str(err.exception))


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
