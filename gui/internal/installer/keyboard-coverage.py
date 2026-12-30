"""Check what the ISO's XKB keymap can type without changing the live seat."""
import ctypes as c
from itertools import product
from string import ascii_letters, digits
import sys


class Names(c.Structure):
    _fields_ = [(name, c.c_char_p) for name in
                ("rules", "model", "layout", "variant", "options")]


def can_type(spec):
    layout, variant, model = (spec.encode("ascii").split(b":") + [b"", b""])[:3]
    # Match the names given to Cage by the ISO supervisor. Python and
    # libxkbcommon are already in the graphical and speech ISO payload.
    names = Names(b"evdev", model or b"pc105", layout, variant, b"")
    xkb = c.CDLL("libxkbcommon.so.0")
    ptr, num = c.c_void_p, c.c_uint32
    signatures = {
        "context_new": (ptr, [c.c_int]),
        "context_unref": (None, [ptr]),
        "context_set_log_level": (None, [ptr, c.c_int]),
        "keymap_new_from_names": (ptr, [ptr, c.POINTER(Names), c.c_int]),
        "keymap_unref": (None, [ptr]),
        "keymap_key_by_name": (num, [ptr, c.c_char_p]),
        "state_new": (ptr, [ptr]),
        "state_unref": (None, [ptr]),
        "state_update_key": (c.c_int, [ptr, num, c.c_int]),
        "state_key_get_utf32": (num, [ptr, num]),
    }
    for name, (result, args) in signatures.items():
        fn = getattr(xkb, "xkb_" + name)
        fn.restype, fn.argtypes = result, args

    context = xkb.xkb_context_new(0)
    if not context:
        return False
    try:
        xkb.xkb_context_set_log_level(context, 10)
        keymap = xkb.xkb_keymap_new_from_names(context, c.byref(names), 0)
        if not keymap:
            return False
        try:
            return has_installer_keys(xkb, keymap)
        finally:
            xkb.xkb_keymap_unref(keymap)
    finally:
        xkb.xkb_context_unref(context)


def has_installer_keys(xkb, keymap):
    # Usernames, group names, app IDs, and typed device paths need these
    # characters. Don't count an unreachable level, a second layout, or
    # the result of an input method or Compose sequence. Sample a normal
    # PC keyboard using its plain, Shift, AltGr, and Shift+AltGr states.
    needed = set(map(ord, ascii_letters + digits + "._-/"))
    for shift, altgr in product((None, b"LFSH", b"RTSH"), (None, b"RALT")):
        state = xkb.xkb_state_new(keymap)
        if not state:
            return False
        try:
            for modifier in filter(None, (shift, altgr)):
                key = xkb.xkb_keymap_key_by_name(keymap, modifier)
                xkb.xkb_state_update_key(state, key, 1)  # XKB_KEY_DOWN
            # XKB adds eight to the Linux evdev keycodes. Limit the
            # scan to keys in the standard PC keyboard range.
            needed.difference_update(xkb.xkb_state_key_get_utf32(state, key)
                                     for key in range(9, 136))
            if not needed:
                return True
        finally:
            xkb.xkb_state_unref(state)
    return False


if __name__ == "__main__":
    sys.exit(0 if can_type(sys.argv[1]) else 1)
