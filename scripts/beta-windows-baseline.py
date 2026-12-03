import subprocess

patch = subprocess.check_output(
    ["git", "show", "--format=", "5b90573", "--", "internal/vm/supervisor.go"]
)
subprocess.run(["git", "apply", "-R", "--ignore-space-change"], input=patch, check=True)
