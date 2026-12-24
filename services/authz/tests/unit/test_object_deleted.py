import json
from unittest.mock import MagicMock
from uuid import uuid4

import pytest

from entrypoints.object_cleanup import delete_blob, remove_grants
from internal.repositories.kafka.object_deleted import Deletion, process


def command():
    generation = str(uuid4())
    return dict(
        event_id=str(uuid4()),
        generation=generation,
        object_id=generation,
        version_id=str(uuid4()),
        blob_id=str(uuid4()),
        retire_object=True,
    )


@pytest.mark.parametrize(
    "changes",
    [
        dict(generation=str(uuid4())),
        dict(blob_id="../other"),
        dict(version_id=None),
        dict(retire_object="false"),
        dict(blob_id=None, retire_object=False),
        dict(event_id=None),
    ],
)
def test_unsafe_command_cannot_delete(changes):
    handler, consumer, msg = MagicMock(), MagicMock(), MagicMock()
    msg.value.return_value = json.dumps(command() | changes).encode()
    process(consumer, msg, handler)
    handler.assert_not_called()
    consumer.commit.assert_called_once_with(message=msg, asynchronous=False)


def test_failed_delete_is_replayed_before_ack():
    consumer, msg, storage = MagicMock(), MagicMock(), MagicMock()
    msg.value.return_value = json.dumps(command()).encode()
    storage.DeleteObject.return_value.success = False
    with pytest.raises(RuntimeError):
        process(consumer, msg, lambda event: delete_blob(storage, event))
    consumer.commit.assert_not_called()
    storage.DeleteObject.return_value.success = True
    process(consumer, msg, lambda event: delete_blob(storage, event))
    consumer.commit.assert_called_once_with(message=msg, asynchronous=False)


def test_reordered_version_gc_never_resolves_key_or_revokes_live_object():
    storage, store = MagicMock(), MagicMock()
    first = command() | dict(retire_object=False)
    final = command() | dict(
        generation=first["generation"], object_id=first["object_id"]
    )
    for data in (final, first, first):
        event = Deletion.parse(json.dumps(data).encode())
        delete_blob(storage, event)
        remove_grants(store, event)
    assert [call.args[0].blob_id for call in storage.DeleteObject.call_args_list] == [
        final["blob_id"],
        first["blob_id"],
        first["blob_id"],
    ]
    store.retire_object.assert_called_once_with(first["generation"])
