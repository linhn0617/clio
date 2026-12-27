#!/usr/bin/env python3
"""Write three made-up Claude Code sessions for the README demo.

Usage: make_home.py DIR   (creates DIR/.claude/projects/...)
Nothing here comes from a real conversation.
"""
import json
import os
import sys


def session(root, project, sid, cwd, day, turns):
    lines, prev = [], None
    for i, (role, text) in enumerate(turns):
        uuid = f"{sid[:8]}-{i:04d}-4000-8000-000000000000"
        message = {"role": role, "content": text if role == "user" else [{"type": "text", "text": text}]}
        if role == "assistant":
            message["model"] = "claude-sonnet-5-6"
        lines.append(json.dumps({
            "type": role, "sessionId": sid, "uuid": uuid, "parentUuid": prev,
            "timestamp": f"2026-12-{day:02d}T0{1 + i // 3}:{(i * 7 + 12) % 60:02d}:00Z",
            "cwd": cwd, "message": message,
        }))
        prev = uuid
    folder = os.path.join(root, ".claude", "projects", project)
    os.makedirs(folder, exist_ok=True)
    with open(os.path.join(folder, sid + ".jsonl"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    root = sys.argv[1]
    session(root, "-Users-me-shop-api", "3f9c1e7a-1111-4111-8111-111111111111", "/Users/me/shop-api", 3, [
        ("user", "The checkout endpoint returns 429 for some customers. Find out why the rate limit kicks in so early."),
        ("assistant", "The limiter keys on the load balancer's IP instead of the client's, so every customer behind it shares one bucket. I'll read X-Forwarded-For in middleware/ratelimit.go and key on the first untrusted hop."),
        ("user", "Do that, and keep the limit at 60 requests per minute."),
        ("assistant", "Done. The rate limit is now per client IP at 60 requests per minute, and TestRateLimitPerClient covers two customers behind the same proxy."),
    ])
    session(root, "-Users-me-shop-api", "b7d204c5-2222-4222-8222-222222222222", "/Users/me/shop-api", 11, [
        ("user", "TestOrderExport fails about one run in ten on CI. Why is it flaky?"),
        ("assistant", "The flaky test compares timestamps that cross a second boundary: the export is stamped with time.Now() twice. Injecting a fixed clock into the exporter makes both calls agree."),
        ("user", "Use the fixed clock and run it a few hundred times."),
        ("assistant", "Fixed. With the injected clock TestOrderExport passed 300 runs in a row."),
    ])
    session(root, "-Users-me-billing", "e41a90d3-3333-4333-8333-333333333333", "/Users/me/billing", 19, [
        ("user", "Invoices for annual plans show the wrong renewal date after an upgrade."),
        ("assistant", "The renewal date was recomputed from the upgrade day. It should only ever move forward from the current period end, so I changed nextRenewal to keep the later of the two dates."),
    ])


if __name__ == "__main__":
    main()
