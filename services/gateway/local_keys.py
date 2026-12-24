"""Generate private local credentials once. Never log or overwrite secrets."""
import argparse
import json
import os
import secrets
import uuid

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("file", choices=[".gateway.env", ".auth.local.env"])
target = parser.parse_args().file
if target == ".auth.local.env":
    data = f"ACCESS_TOKEN_SECRET={secrets.token_hex(48)}\nREFRESH_TOKEN_SECRET={secrets.token_hex(48)}\n"
else:
    keys = [
        dict(id=secrets.token_hex(10), secret=secrets.token_hex(24),
             user=str(uuid.uuid4()), admin=admin)
        for admin in (True, False)
    ]
    data = "GATEWAY_KEYS='" + json.dumps(keys) + "'\n"

with open(target, "x", opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
    f.write(data)
