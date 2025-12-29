## Guards to implement

### 1. Resource Exhaustion & Denial of Service

Tests to ensure a single submission cannot crash the judge or starve other users.

**Memory**

* [x] **Heap Overflow:** Program allocates memory in a loop until it hits the limit (e.g., `while(1) malloc(1MB)`).
* [x] **Stack Overflow:** Deep recursion exceeding stack size (check `ulimit -s` behavior).
* [x] **Static Memory:** Declaring massive global arrays (e.g., `int arr[10^9]`) causing segfaults or slow load times.
* [x] **OOM Killer check:** Ensure the OS/Container OOM killer kills *only* the user process, not the worker daemon.

**CPU & Time**

* [x] **Infinite Loop:** Standard `while(true)` to ensure TLE works.
* [x] **Sleep/Stall:** Code that calls `sleep(1000)` to hold the worker hostage.
* [ ] **Clock Spoofing:** Attempting to alter or trick the system clock to bypass time measurement.

**Process & System**

* [x] **Fork Bomb:** Recursive process creation (`while(1) fork()`) to exhaust PID limits.
* [ ] **Zombie Processes:** Ensure killed processes are properly reaped and don't remain as zombies.
* [ ] **Disk Filling:** Writing massive files to `/tmp` or `cwd` to exhaust disk space.
* [ ] **Output Flooding:** Printing gigabytes of text to `stdout/stderr` (should truncate or error out).

### 2. Filesystem & Information Leakage

Tests to ensure isolation of the file system.

**Read Access**

* [ ] **Read System Files:** Attempt to read `/etc/passwd`, `/etc/shadow`, `/etc/hosts`.
* [ ] **Read Environment:** Access `/proc/self/environ` to look for API keys/secrets passed to the runner.
* [ ] **Read Neighboring Processes:** Access `/proc/[pid]/cmdline` of other running processes.
* [x] **Read Judge Source:** Attempt to find and read the source code of the judge script itself.

**Write/Execute Access**

* [x] **Write to Root:** Attempt to create files in `/`, `/bin`, or `/usr`.
* [x] **Overwrite Binaries:** Attempt to overwrite standard tools like `ls`, `cat`, or the compiled executable itself.
* [x] **Execution:** Attempt to execute `/bin/sh`, `/bin/bash`, or `/usr/bin/python` directly via `system()` or `execve()`.

**Path Attacks**

* [ ] **Directory Traversal:** Using `../../` in file operations to escape the sandbox directory.
* [ ] **Symlink Attack:** Creating a symlink to `/etc/passwd` and trying to read the link.

### 3. Network Isolation

Tests to ensure the code cannot communicate with the outside world.

* [x] **External Ping:** Attempt to ping `8.8.8.8`.
* [x] **DNS Resolution:** Attempt to resolve `google.com`.
* [x] **Package Install:** Attempt to use `pip`, `npm`, or `apt` to download packages.
* [x] **Localhost Scan:** Attempt to connect to `localhost` ports (e.g., Redis on 6379, Postgres on 5432).
* [x] **Socket Binding:** Attempt to bind a port (`listen`) and wait for connections.

### 4. Compilation & Build-Time Attacks

Tests for attacks that happen *during* the compilation phase (before execution).

* [ ] **Compiler Bomb (C++ Templates):** Deeply nested templates that crash the compiler or exhaust RAM.
* [ ] **Macro Expansion Bomb:** C macros that expand exponentially (Billion Laughs attack).
* [ ] **Include infinite file:** `#include "/dev/random"` or `#include "/dev/zero"`.
* [ ] **Huge Source File:** Submitting a 50MB source code file to test compiler timeout.
* [ ] **Linker Time:** Code with thousands of symbols that takes excessive time to link.

### 5. System Calls & Kernel Security

Advanced tests for breaking out of the sandbox.

* [x] **Root Privilege Check:** Run `whoami` or check `getuid()` (must NOT be 0/root).
* [x] **Unsafe Syscalls:** Attempt `chroot`, `setuid`, `mount`, `pivot_root`.
* [x] **Kernel Ring Buffer:** Attempt to read `dmesg` to see kernel logs (best output 😂).
* [ ] **Inline Assembly:** Using `asm("...")` to execute raw instructions or bypass language restrictions.
* [ ] **Container Escape:** (If using Docker) Attempt to mount devices or access `/var/run/docker.sock`.

### 6. Language Specific Quirks

Language-specific vectors that often bypass generic rules.

**Java**

* [ ] **JVM Memory Overhead:** Ensure the JVM startup memory isn't counted against the user's algorithm limit.
* [ ] **Security Manager:** Attempt to disable the Java Security Manager (if using one).
* [ ] **Thread Limit:** Java creates daemon threads (GC); ensure strict thread limits don't kill valid Java programs.

**Python**

* [ ] **Introspection:** Using `inspect` or `gc.get_objects()` to find sensitive objects in memory.
* [ ] **Import Hacks:** `import os; os.system('rm -rf /')`.
* [ ] **Bytecode Injection:** Attempting to load malicious `.pyc` files.

**C/C++**

* [ ] **Pragmas:** Using `#pragma` to change compiler behavior unexpectedly.
* [ ] **Undefined Behavior:** Ensure UB (like integer overflow) doesn't crash the runner, just the user program.

### 7. Malicious Input/Output

* [ ] **Binary Output:** Writing null bytes or non-printable characters to `stdout` (can corrupt logs).
* [ ] **Encoding Issues:** Outputting invalid UTF-8 sequences.