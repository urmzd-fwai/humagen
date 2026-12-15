"""Check the worker and thread counts the deployment gives gunicorn."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("guard_gunicorn_conf", Path(__file__).with_name("gunicorn.conf.py"))
conf = importlib.util.module_from_spec(spec)
spec.loader.exec_module(conf)


class GunicornCountsTest(unittest.TestCase):
    def test_one_each_when_left_out(self):
        self.assertEqual(conf.count("GUARD_WORKERS", {}), 1)
        self.assertEqual(conf.count("GUARD_WORKERS", {"GUARD_WORKERS": ""}), 1)

    def test_what_the_chart_sets(self):
        self.assertEqual(conf.count("GUARD_WORKERS", {"GUARD_WORKERS": "3"}), 3)
        self.assertEqual(conf.count("GUARD_THREADS", {"GUARD_THREADS": "8"}), 8)

    def test_a_count_outside_its_bounds_stops_the_start(self):
        for bad in ("0", "-1", "65", "two", "1.5"):
            with self.assertRaises(ValueError):
                conf.count("GUARD_THREADS", {"GUARD_THREADS": bad})


if __name__ == "__main__":
    unittest.main()
