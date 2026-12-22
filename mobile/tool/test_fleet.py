import hashlib
import unittest
from fleet import plan

class Rollout(unittest.TestCase):
    raw = (b"device_alias,platform,build,group\n"
           b"a,android,81002,pilot\nb,android,71900,wave\nc,ios,71900,stable\n")
    def test_verified_prior_wave(self):
        digest = hashlib.sha256(self.raw).hexdigest()
        p = plan(self.raw, "wave", digest, 81002, False)
        self.assertEqual([x["action"] for x in p["devices"]], ["current","stage_apk","wait"])
        self.assertFalse(p["devices"][1]["meets_floor"])
        for data in [self.raw, self.raw + b"d,android,81002,wave\n"]:
            with self.assertRaises(ValueError):
                plan(data, "wave", None, 81002, False)
        with self.assertRaises(ValueError):
            plan(self.raw, "stable", digest, 81002, False)
        with self.assertRaises(ValueError):
            plan(self.raw+b"d,android,81002,wave\n", "wave", digest, 81002, False)

    def test_cross_major_inventory(self):
        raw = self.raw + b"d,android,89999,pilot\n"
        self.assertEqual(plan(raw, "pilot", None, 70000, False)["devices"][-1]["action"], "manual_review")
        for value in (b"69999", b"90000", b"8010"):
            with self.assertRaises(ValueError):
                plan(raw.replace(b"89999", value), "pilot", None, 70000, False)

    def test_halt_and_reject_credentials(self):
        p = plan(self.raw, "stable", None, 81002, True)
        self.assertTrue(all(x["action"]=="pause" for x in p["devices"]))
        for bad in [self.raw+b"a,ios,71900,wave\n", self.raw.replace(b"group",b"group,token"),
                    self.raw+b"=bad,ios,71900,wave\n"]:
            with self.assertRaises(ValueError):
                plan(bad, "pilot", None, 81002, False)

if __name__ == "__main__":
    unittest.main()
