import json
from pathlib import Path
import tempfile
import unittest

from chat_writer import append_message


class ChatWriterTest(unittest.TestCase):
    def test_appends_valid_assistant_message(self):
        with tempfile.TemporaryDirectory() as tmp:
            transcript = Path(tmp) / "transcript.jsonl"
            append_message(transcript)
            append_message(transcript)
            messages = [json.loads(line) for line in transcript.read_text(encoding="utf-8").splitlines()]
            self.assertEqual(len(messages), 2)
            self.assertTrue(all(message["type"] == "assistant" for message in messages))
            self.assertTrue(all(message["message"]["content"][0]["text"] == "Сообщение готовности стенда" for message in messages))


if __name__ == "__main__":
    unittest.main()
