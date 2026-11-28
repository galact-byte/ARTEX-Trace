"""Capture one process window with Win32 and the Python standard library."""

import ctypes
from ctypes import wintypes
import pathlib
import struct
import sys
import zlib


def capture(process_id, destination):
    if process_id <= 0:
        raise ValueError("Window capture requires a target process")
    user = ctypes.WinDLL("user32", use_last_error=True)
    gdi = ctypes.WinDLL("gdi32", use_last_error=True)
    callback_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
    for library, name, arguments, result in (
        (user, "EnumWindows", [callback_type, wintypes.LPARAM], wintypes.BOOL),
        (user, "GetWindowThreadProcessId", [wintypes.HWND, ctypes.POINTER(wintypes.DWORD)], wintypes.DWORD),
        (user, "IsWindowVisible", [wintypes.HWND], wintypes.BOOL),
        (user, "GetWindowRect", [wintypes.HWND, ctypes.POINTER(wintypes.RECT)], wintypes.BOOL),
        (user, "GetWindowDC", [wintypes.HWND], wintypes.HDC),
        (user, "ReleaseDC", [wintypes.HWND, wintypes.HDC], ctypes.c_int),
        (user, "PrintWindow", [wintypes.HWND, wintypes.HDC, wintypes.UINT], wintypes.BOOL),
        (gdi, "CreateCompatibleDC", [wintypes.HDC], wintypes.HDC),
        (gdi, "DeleteDC", [wintypes.HDC], wintypes.BOOL),
        (gdi, "CreateCompatibleBitmap", [wintypes.HDC, ctypes.c_int, ctypes.c_int], wintypes.HBITMAP),
        (gdi, "SelectObject", [wintypes.HDC, wintypes.HANDLE], wintypes.HANDLE),
        (gdi, "DeleteObject", [wintypes.HANDLE], wintypes.BOOL),
        (gdi, "GetDIBits", [wintypes.HDC, wintypes.HBITMAP, wintypes.UINT, wintypes.UINT,
                           ctypes.c_void_p, ctypes.c_void_p, wintypes.UINT], ctypes.c_int),
    ):
        function = getattr(library, name)
        function.argtypes, function.restype = arguments, result

    windows = []

    @callback_type
    def find_window(window, unused):
        owner = wintypes.DWORD()
        user.GetWindowThreadProcessId(window, ctypes.byref(owner))
        if owner.value == process_id and user.IsWindowVisible(window):
            windows.append(window)
            return False
        return True

    print("capture: locate target window", flush=True)
    user.EnumWindows(find_window, 0)
    if not windows:
        raise ValueError("Target process has no visible window")
    window = windows[0]
    bounds = wintypes.RECT()
    if not user.GetWindowRect(window, ctypes.byref(bounds)):
        raise ctypes.WinError(ctypes.get_last_error())
    width, height = bounds.right - bounds.left, bounds.bottom - bounds.top
    if width <= 0 or height <= 0 or width * height > 16_777_216:
        raise ValueError("Invalid target window dimensions")

    source, memory, bitmap = None, None, None
    try:
        source = user.GetWindowDC(window)
        if not source:
            raise ctypes.WinError(ctypes.get_last_error())
        memory = gdi.CreateCompatibleDC(source)
        bitmap = gdi.CreateCompatibleBitmap(source, width, height)
        if not memory or not bitmap:
            raise ctypes.WinError(ctypes.get_last_error())
        previous = gdi.SelectObject(memory, bitmap)
        if not previous or previous == ctypes.c_void_p(-1).value:
            raise ctypes.WinError(ctypes.get_last_error())
        print("capture: render target window", flush=True)
        try:
            if not user.PrintWindow(window, memory, 2):
                raise ctypes.WinError(ctypes.get_last_error())
        finally:
            # GetDIBits requires the bitmap to be deselected from its DC.
            gdi.SelectObject(memory, previous)
        size = width * height * 4
        pixels = ctypes.create_string_buffer(size)
        info = ctypes.create_string_buffer(struct.pack("<IiiHHIIiiII", 40, width, -height, 1, 32, 0, size, 0, 0, 0, 0))
        if gdi.GetDIBits(source, bitmap, 0, height, pixels, info, 0) != height:
            raise ctypes.WinError(ctypes.get_last_error())
        rgba = bytearray(pixels.raw)
    finally:
        if bitmap:
            gdi.DeleteObject(bitmap)
        if memory:
            gdi.DeleteDC(memory)
        if source:
            user.ReleaseDC(window, source)

    rgba[0::4], rgba[2::4] = rgba[2::4], rgba[0::4]
    rgba[3::4] = b"\xff" * (width * height)
    rows = b"".join(b"\x00" + rgba[offset:offset + width * 4] for offset in range(0, len(rgba), width * 4))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")
    print("capture: save target image", flush=True)
    destination.write_bytes(png)


if __name__ == "__main__":
    capture(int(sys.argv[1]), pathlib.Path(sys.argv[2]))
