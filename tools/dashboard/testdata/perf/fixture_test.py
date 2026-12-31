import json
import tempfile
from pathlib import Path
import unittest

from fixture import create_fixture


class FixtureTest(unittest.TestCase):
    def test_distribution_and_isolation(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp) / "home"
            root = create_fixture(home, project_count=3, document_count=8)
            projects = sorted(root.iterdir())
            self.assertEqual(len(projects), 3)
            self.assertEqual([len(list((p / "docs" / "tasks").glob("*.md"))) for p in projects], [3, 3, 2])
            self.assertTrue(all((p / ".git").is_dir() for p in projects))
            self.assertTrue(all((p / "docs" / "TASKS-archive.md").is_file() for p in projects))
            transcripts = list((home / ".claude" / "projects").glob("*/*.jsonl"))
            self.assertEqual(len(transcripts), 2)
            transcripts = [path for path in transcripts if path.name == "perf-chat.jsonl"]
            messages = [json.loads(line) for line in transcripts[0].read_text(encoding="utf-8").splitlines()]
            self.assertEqual(messages[1]["message"]["content"][0]["text"], "Сообщение готовности стенда")
            with self.assertRaises(FileExistsError):
                create_fixture(home)


if __name__ == "__main__":
    unittest.main()
