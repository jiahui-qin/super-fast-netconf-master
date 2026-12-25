#!/usr/bin/env python3
"""Contract test for bench/data/seed.json against example-system.

Run: python3 bench/test_seed.py   (also part of: make test-harness)

The benchmark seed must be a valid example-system:system configuration:
  - RFC 7951 top-level wrapper {"example-system:system": {...}} (PUT to
    /restconf/data/example-system:system);
  - mandatory hostname present and valid;
  - 32 interface entries (<= the model's list max-elements, currently 64);
  - unique interface names, mtu in 68..9216, boolean enabled, identityref type
    qualified with the defining module name (example-system:ethernet), and
    admin-state one of up/down/testing.

This test catches drift between the example model (max-elements/typedefs) and
the seed before a benchmark run: if it fails, the harness seed PUT would fail
with invalid-value and produce no METRIC lines.
"""

import json
import os
import re
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
SEED = os.path.join(HERE, "data", "seed.json")
EXAMPLE_YANG = os.path.join(ROOT, "models", "examples", "example-system@2026-12-25.yang")


def max_elements_for_interface():
    with open(EXAMPLE_YANG, encoding="utf-8") as f:
        text = f.read()
    m = re.search(r"list\s+interface\s*\{.*?max-elements\s+(\d+)\s*;", text, re.S)
    if not m:
        raise AssertionError("example-system: list interface max-elements not found")
    return int(m.group(1))


class SeedContractTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with open(SEED, encoding="utf-8") as f:
            cls.seed = json.load(f)
        cls.max_elements = max_elements_for_interface()

    def test_wrapper_and_required_hostname(self):
        self.assertEqual(list(self.seed.keys()), ["example-system:system"])
        system = self.seed["example-system:system"]
        self.assertIsInstance(system, dict)
        hostname = system.get("hostname")
        self.assertIsInstance(hostname, str)
        self.assertTrue(hostname, "mandatory hostname must be non-empty")
        self.assertLessEqual(len(hostname), 63)
        self.assertRegex(hostname, r"^[a-zA-Z0-9][a-zA-Z0-9.-]*$")

    def test_interface_count_within_model_max_elements(self):
        ifaces = self.seed["example-system:system"].get("interface")
        self.assertIsInstance(ifaces, list)
        self.assertEqual(len(ifaces), 32, "seed contract: 32 interfaces")
        self.assertLessEqual(len(ifaces), self.max_elements,
                             f"seed has {len(ifaces)} interfaces but example-system allows {self.max_elements}")
        self.assertGreaterEqual(self.max_elements, 32)

    def test_interface_entries_valid(self):
        ifaces = self.seed["example-system:system"]["interface"]
        names = set()
        for i, iface in enumerate(ifaces):
            with self.subTest(index=i):
                self.assertIsInstance(iface, dict)
                name = iface.get("name")
                self.assertIsInstance(name, str)
                self.assertTrue(1 <= len(name) <= 64)
                self.assertNotIn(name, names, "duplicate list key")
                names.add(name)
                if "mtu" in iface:
                    self.assertIsInstance(iface["mtu"], int)
                    self.assertTrue(68 <= iface["mtu"] <= 9216)
                if "enabled" in iface:
                    self.assertIsInstance(iface["enabled"], bool)
                if "type" in iface:
                    self.assertRegex(iface["type"], r"^example-system:[A-Za-z0-9_.-]+$")
                    self.assertIn(iface["type"], {"example-system:ethernet", "example-system:loopback"})
                if "admin-state" in iface:
                    self.assertIn(iface["admin-state"], {"up", "down", "testing"})
        self.assertEqual(len(names), 32)

    def test_dns_servers_are_strings(self):
        dns = self.seed["example-system:system"].get("dns-server")
        if dns is not None:
            self.assertIsInstance(dns, list)
            for v in dns:
                self.assertIsInstance(v, str)


if __name__ == "__main__":
    unittest.main(verbosity=2)
