"""Emit the direct XKB sign-in characters by Linux evdev keycode and level."""
import ctypes as c
import json
import sys


class Names(c.Structure):
    _fields_ = [(name, c.c_char_p) for name in
                ("rules", "model", "layout", "variant", "options")]


xkb = c.CDLL("libxkbcommon.so.0")
ptr, keycode = c.c_void_p, c.c_uint32
for name, result, args in (
    ("context_new", ptr, [c.c_int]),
    ("keymap_new_from_names", ptr, [ptr, c.POINTER(Names), c.c_int]),
    ("state_new", ptr, [ptr]),
    ("state_unref", None, [ptr]),
    ("state_update_key", c.c_int, [ptr, keycode, c.c_int]),
    ("state_key_get_utf32", c.c_uint32, [ptr, keycode]),
):
    fn = getattr(xkb, "xkb_" + name)
    fn.restype, fn.argtypes = result, args

layout, _, variant = sys.argv[1].partition(":")
names = Names(b"evdev", b"pc105", layout.encode("ascii"), variant.encode("ascii"), b"")
context = xkb.xkb_context_new(2)  # XKB_CONTEXT_NO_ENVIRONMENT_NAMES
assert context
keymap = xkb.xkb_keymap_new_from_names(context, c.byref(names), 0)
assert keymap, sys.argv[1]
levels = {}
for level, modifiers in (("plain", ()), ("shift", (42,)),
                         ("altgr", (100,)), ("shift_altgr", (42, 100))):
    state = xkb.xkb_state_new(keymap)
    assert state
    for code in modifiers:
        xkb.xkb_state_update_key(state, code + 8, 1)  # XKB_KEY_DOWN
    levels[level] = [xkb.xkb_state_key_get_utf32(state, code + 8) for code in range(128)]
    xkb.xkb_state_unref(state)
json.dump(levels, sys.stdout)
