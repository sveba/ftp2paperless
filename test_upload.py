import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("processScans.sh").read_text()
LOOKUP = SCRIPT[SCRIPT.index("  TAGS=$("):SCRIPT.index("  mkdir -p")]
UPLOAD = SCRIPT[SCRIPT.index('\nfor file in '):]
MOCK_CURL = '''
curl() {
  case "${!#}" in
    *'/api/tags/'*) printf '%s' "$TAG_RESPONSE"; return "$LOOKUP_STATUS" ;;
    *)
      [[ "$1" == --fail && "$6" == "document=@$PAPERLESS_DIR/to_upload/scan with spaces.pdf" && "$8" == tags=42 ]] || return 99
      return "$UPLOAD_STATUS" ;;
  esac
}
'''


class UploadTest(unittest.TestCase):
    def test_tag_lookup_and_upload(self):
        for response, lookup_status, upload_status, success in (
            ('{"results":[{"id":42,"name":"to_paperless_ai"}]}', 0, 0, True),
            ('{"results":[{"id":42,"name":"to_paperless_ai"}]}', 0, 22, False),
            ('{"results":[{"id":42,"name":"to_paperless_ai"}]}', 0, 7, False),
            ('{"results":[]}', 0, 0, False),
            ('{"results":[{"id":42,"name":"another_tag"}]}', 0, 0, False),
            ('invalid json', 0, 0, False),
            ('', 22, 0, False),
        ):
            with self.subTest(response=response, upload_status=upload_status):
                with tempfile.TemporaryDirectory() as directory:
                    folder = Path(directory) / "to_upload"
                    folder.mkdir()
                    pdf = folder / "scan with spaces.pdf"
                    pdf.write_bytes(b"test")
                    result = subprocess.run(
                        ["bash", "-c", MOCK_CURL + LOOKUP + UPLOAD],
                        env=dict(os.environ, PAPERLESS_DIR=directory,
                                 TO_UPLOAD_DIR="to_upload", PAPERLESS_TOKEN="test",
                                 TAG_RESPONSE=response, LOOKUP_STATUS=str(lookup_status),
                                 UPLOAD_STATUS=str(upload_status)),
                        capture_output=True, text=True,
                    )
                    self.assertEqual(result.returncode, 0 if success else 1, result.stderr)
                    self.assertEqual(pdf.exists(), not success)


if __name__ == "__main__":
    unittest.main()
