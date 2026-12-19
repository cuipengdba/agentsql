import hashlib
import unittest
from fleet import plan

class Rollout(unittest.TestCase):
    raw = (b"device_alias,platform,build,group\n"
           b"a,android,72001,pilot\nb,android,71900,wave\nc,ios,71900,stable\n")
    def test_verified_prior_wave(self):
        digest = hashlib.sha256(self.raw).hexdigest()
        p = plan(self.raw, "wave", digest, 72001, False)
        self.assertEqual([x["action"] for x in p["devices"]], ["current","stage_apk","wait"])
        self.assertFalse(p["devices"][1]["meets_floor"])
        for data in [self.raw, self.raw + b"d,android,72001,wave\n"]:
            with self.assertRaises(ValueError):
                plan(data, "wave", None, 72001, False)
        with self.assertRaises(ValueError):
            plan(self.raw, "stable", digest, 72001, False)
        with self.assertRaises(ValueError):
            plan(self.raw+b"d,android,72001,wave\n", "wave", digest, 72001, False)

    def test_halt_and_reject_credentials(self):
        p = plan(self.raw, "stable", None, 72001, True)
        self.assertTrue(all(x["action"]=="pause" for x in p["devices"]))
        for bad in [self.raw+b"a,ios,71900,wave\n", self.raw.replace(b"group",b"group,token"),
                    self.raw+b"=bad,ios,71900,wave\n"]:
            with self.assertRaises(ValueError):
                plan(bad, "pilot", None, 72001, False)

if __name__ == "__main__":
    unittest.main()
