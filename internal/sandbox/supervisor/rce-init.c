/*
 * rce-init: per-run supervisor executed inside every sandbox run container.
 *
 * It runs the submission as a child process and reports the child's peak
 * resident memory (ru_maxrss) and CPU time (user + system) from wait4. Both
 * are exact even for programs that finish in milliseconds, unlike Docker's
 * ~1s stats sampling or wall time measured around container startup.
 *
 * Protocol (see supervisor.go):
 *   - The first stdin line is a per-run nonce from the worker. It is consumed
 *     here before the child starts, so the submission never sees it.
 *   - After the child exits, one line
 *     "\n<nonce> maxrss_kb=<n> cpu_us=<n>\n" is written
 *     to stderr. The worker accepts only the line carrying its nonce and
 *     strips it, so user code cannot forge a report.
 *   - The exit status mirrors the child: its exit code, or 128+signal.
 *
 * Kept tiny and statically linked: a forked child inherits its parent's
 * resident set until exec, so a large supervisor would inflate every report.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/wait.h>
#include <unistd.h>

#define NONCE_MAX 64

int main(int argc, char **argv) {
  if (argc < 2) return 126;

  /* Not dumpable: same-uid processes (the submission) cannot read this
   * process's memory through /proc/<pid>/mem to recover the nonce. */
  prctl(PR_SET_DUMPABLE, 0, 0, 0, 0);

  char nonce[NONCE_MAX + 1];
  size_t n = 0;
  for (;;) { /* byte-at-a-time so no submission input is consumed */
    char c;
    ssize_t r = read(0, &c, 1);
    if (r < 0 && errno == EINTR) continue;
    if (r <= 0) return 125;
    if (c == '\n') break;
    if (n == NONCE_MAX) return 125;
    nonce[n++] = c;
  }
  nonce[n] = '\0';

  pid_t pid = fork();
  if (pid < 0) return 124;
  if (pid == 0) {
    execvp(argv[1], argv + 1);
    _exit(127);
  }

  int status;
  struct rusage ru;
  while (wait4(pid, &status, 0, &ru) < 0) {
    if (errno != EINTR) return 124;
  }
  long long cpu_us =
      (long long)(ru.ru_utime.tv_sec + ru.ru_stime.tv_sec) * 1000000LL +
      ru.ru_utime.tv_usec + ru.ru_stime.tv_usec;
  dprintf(2, "\n%s maxrss_kb=%ld cpu_us=%lld\n", nonce, ru.ru_maxrss, cpu_us);

  if (WIFEXITED(status)) return WEXITSTATUS(status);
  if (WIFSIGNALED(status)) return 128 + WTERMSIG(status);
  return 1;
}
