"""Generate local SigV4 credentials once. Never log the secret or overwrite keys."""
import json
import os
import secrets
import uuid

keys = [
    dict(id=secrets.token_hex(10), secret=secrets.token_hex(24),
         user=str(uuid.uuid4()), admin=admin)
    for admin in (True, False)
]
with open(".gateway.env", "x", opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
    f.write("GATEWAY_KEYS='" + json.dumps(keys) + "'\n")
