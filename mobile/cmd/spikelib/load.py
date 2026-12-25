# THROWAWAY SPIKE: loads the library as another program would and runs its self-test.
import ctypes, platform, sys
lib = ctypes.CDLL(sys.argv[1])
lib.QwidSelfTest.restype = ctypes.c_void_p
lib.QwidFree.argtypes = [ctypes.c_void_p]
p = lib.QwidSelfTest()
msg = ctypes.string_at(p).decode()
lib.QwidFree(p)
print(platform.platform(), platform.machine(), "->", msg or "self-test and roster OK")
sys.exit(1 if msg else 0)
