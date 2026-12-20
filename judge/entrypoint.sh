#!/bin/sh
set -e

# Configure cgroups v2 root for ioi/isolate inside a privileged container.
if [ -f /sys/fs/cgroup/cgroup.controllers ]; then
    mkdir -p /sys/fs/cgroup/init /sys/fs/cgroup/isolate /run/isolate/locks /var/local/lib/isolate
    if [ -f /sys/fs/cgroup/cgroup.procs ]; then
        for p in $(cat /sys/fs/cgroup/cgroup.procs 2>/dev/null || true); do
            echo "$p" > /sys/fs/cgroup/init/cgroup.procs 2>/dev/null || true
        done
    fi
    for c in $(cat /sys/fs/cgroup/cgroup.controllers 2>/dev/null || true); do
        case "$c" in
            cpu|cpuset|io|memory|pids)
                echo "+$c" > /sys/fs/cgroup/cgroup.subtree_control 2>/dev/null || true
                ;;
        esac
    done
    for c in $(cat /sys/fs/cgroup/isolate/cgroup.controllers 2>/dev/null || true); do
        case "$c" in
            cpu|cpuset|io|memory|pids)
                echo "+$c" > /sys/fs/cgroup/isolate/cgroup.subtree_control 2>/dev/null || true
                ;;
        esac
    done
    echo /sys/fs/cgroup/isolate > /run/isolate/cgroup
fi

exec /usr/local/bin/rust-judge "$@"
