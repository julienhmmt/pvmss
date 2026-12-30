import unittest

from audit_snat import compare


class AuditTest(unittest.TestCase):
    def test_shared_conntrack_and_per_subnet_nat(self):
        nat = "POSTROUTING -s 192.0.2.0/24 -o test0 -j SNAT --to-source 198.51.100.1"
        ct = "PREROUTING -i fwbr+ -j CT --zone 1"
        hooks = [f"post-up iptables -t nat -A {nat}", f"post-up iptables -t raw -I {ct}"]
        hooks += [hooks[1], f"post-down iptables -t nat -D {nat}"]
        live = {"nat": [f"-A {nat}"] * 2, "raw": [f"-A {ct}"] * 4}
        self.assertEqual(compare(hooks, live), [("nat", 1, 2), ("raw", 2, 4)])
        self.assertEqual(compare(hooks, {"nat": [], "raw": []}), [("nat", 1, 0), ("raw", 2, 0)])

    def test_ignore_unrelated_rules(self):
        self.assertEqual(compare(["post-up echo hello"], {"nat": ["-A OTHER -j SNAT"]}), [])


if __name__ == "__main__":
    unittest.main()
