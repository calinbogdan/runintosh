# What Vercel allows for connections from nodes

Research for [issue 19](https://github.com/calinbogdan/runintosh/issues/19). Checked 2026-12-31 against current docs. Nothing was deployed or measured. Statements marked **Inference** are reasoning from the cited facts; **Unconfirmed** means no primary source settled it.

## Answer in brief

- **All four methods work on Vercel, including WebSockets**, which became generally available on [20 October 2026](https://vercel.com/changelog/websocket-support-is-now-generally-available).
- **No connection is permanent.** Vercel ends each one at the function's maximum duration: 300 s on Hobby, 800 s on Pro, 1,800 s on Pro in beta. Every design needs reconnecting and catching up.
- **Held connections are billed for memory, shared by the instance.** One 2 GB instance kept busy all month costs about $15.50 in Washington, D.C., however many nodes share it. Polling costs per node: about $0.92 a month at 10 s, $0.31 at 30 s.
- **The request that creates an action usually lands on a different instance from the one holding the node's connection.** Something shared must carry the news. With only Postgres, that is a table to check, optionally with `LISTEN/NOTIFY` as a wake-up.
- **Regular contact from nodes keeps Neon awake all month** if it touches the database: from about $19 on Neon's Launch plan, whichever method is used.
- **Portable:** plain HTTP polling, long polling, SSE, standard WebSockets, Postgres tables and `LISTEN/NOTIFY`. **Not portable:** Vercel Queues, Schedules, `upgradeWebSocket()`, and Neon Functions.

**Recommendation, for a later ticket to decide:** keep actions as rows in Postgres and have nodes fetch them over plain HTTP, starting with polling. Let the server hold that same request open (long polling) when faster delivery is worth it. This is the smallest portable design, and it leaves WebSockets open as a later addition.

## Comparison

Costs are per month (730 h) in Vercel's Washington, D.C. region, before Pro's $20 credit. See [Cost](#cost) for the working.

| | Polling | Long polling | Server-sent events | WebSockets |
|---|---|---|---|---|
| Longest single connection | One short request | 300 s Hobby, 800 s Pro, 1,800 s beta | Same | Same |
| When an action reaches the node | Half the interval on average, the full interval at worst, plus the request | As soon as the server notices it | As soon as the server notices it | As soon as the server notices it |
| Vercel cost | About $0.92 per node at 10 s; $0.31 at 30 s; $0.15 at 60 s | About $15.50 per busy instance, plus $0.17 per node at 50 s holds | About $15.50 per busy instance, plus about $0.01 per node | Same as SSE |
| Node to orchestrator | Any request | Any request | Needs separate requests | Same connection |
| Reconnect logic | None | Built in: ask again | Needed | Needed |
| Works behind an ordinary reverse proxy | Yes | Yes, if the hold is shorter than the proxy's timeout | Needs buffering off and heartbeats | Needs upgrade headers and heartbeats |
| Depends on Vercel or Neon | No | No | No | No, if built on Node's own HTTP server |

"As soon as the server notices it" depends on [how the server learns of the action](#how-an-action-reaches-the-right-connection): under a second with `LISTEN/NOTIFY`, or up to the server's own check interval.

## Vercel's limits

### Duration

| Plan | Default | Maximum | Beta maximum |
|---|---|---|---|
| Hobby | 300 s | 300 s | None |
| Pro and Enterprise | 300 s | 800 s | 1,800 s |

- The beta maximum must be set on each function and needs a supported runtime. ([duration](https://vercel.com/docs/functions/configuring-functions/duration))
- The limit [includes streaming time](https://vercel.com/docs/functions/limitations#max-duration), so a stream does not extend it. A function that has not answered by then returns a 504, so a long poll should answer "nothing yet" well before the limit.
- WebSockets [close at the maximum duration](https://vercel.com/docs/functions/websockets) and follow the same limits and pricing as other invocations.
- Vercel [does not recommend beta products](https://vercel.com/docs/release-phases#beta) for full production use.
- The Edge runtime has [separate limits](https://vercel.com/docs/functions/limitations#edge-runtime) (first byte within 25 s, 300 s of streaming), and running standalone functions on it is [deprecated](https://vercel.com/docs/fluid-compute#available-runtime-support).

### Concurrency

- Functions [scale automatically](https://vercel.com/docs/functions/limitations), and one instance [can serve many requests at once](https://vercel.com/docs/fluid-compute#optimized-concurrency).
- **Unconfirmed: how many held connections share an instance.** Vercel publishes no limit. It says instances in production [regularly handle dozens of concurrent requests, with peaks above 250](https://vercel.com/blog/scale-to-one-how-fluid-solves-cold-starts), and that its router [decides from live load](https://vercel.com/blog/fluid-how-we-built-serverless-servers). This sets the cost of every held method.
- Each instance has [1,024 file descriptors](https://vercel.com/docs/functions/limitations#file-descriptors), shared by everything it runs, including database connections.

### Idle connections

- Over HTTP/2, Vercel [sends `PING` frames](https://vercel.com/docs/functions/configuring-functions/duration#extended-max-duration-beta) while a response is idle. Over HTTP/1.1 it cannot, and warns that clients and networks in between may close idle connections, so it advises sending heartbeats. The note appears in the section on the beta maximum; whether it covers shorter functions is **unconfirmed**.
- **Unconfirmed:** any fixed idle timeout for streams or WebSockets on Vercel. The docs give none.
- If a node disappears, its function can keep running, and billing memory, until the limit. Stopping early is [opt-in and Node.js only](https://vercel.com/docs/functions/functions-api-reference#cancel-requests), through `supportsCancellation`. It is a Vercel setting, but the code uses the standard `request.signal`.

### Deployments

After a deployment, open WebSockets [can stay on the previous version until they close](https://vercel.com/docs/functions/websockets#manage-persistent-state). Old and new orchestrator code therefore run together for up to the maximum duration.

### Plan

Hobby is for [personal or non-commercial use only](https://vercel.com/legal/terms), so the managed orchestrator needs Pro: [$20 a month, with $20 of usage credit](https://vercel.com/docs/plans/pro-plan).

## Cost

### Prices used

| Item | Washington, D.C. | Frankfurt |
|---|---|---|
| Memory, per GB-hour | $0.0106 | $0.0152 |
| Active CPU, per hour | $0.128 | $0.184 |
| CDN requests, per million | $2.00 | $2.60 |
| Transfer to clients / to functions, per GB | $0.15 / $0.06 | $0.15 / $0.06 |

Sources: [Washington, D.C.](https://vercel.com/docs/pricing/regional-pricing/iad1), [Frankfurt](https://vercel.com/docs/pricing/regional-pricing/fra1). Invocations are [$0.60 per million](https://vercel.com/docs/functions/usage-and-pricing) everywhere. CDN prices follow [where the request comes from](https://vercel.com/docs/manage-cdn-usage), not where the function runs.

### Held connections: long polling, SSE and WebSockets

- Memory is billed [per instance until its last request finishes](https://vercel.com/docs/functions/usage-and-pricing#provisioned-memory), including waiting time. CPU is billed only while code runs. Vercel says outright that [an idle WebSocket still counts towards memory](https://vercel.com/docs/functions/websockets#limits-and-pricing).
- Functions get [2 GB by default](https://vercel.com/docs/functions/configuring-functions/memory), and the choices are 2 GB or 4 GB.
- One instance held open all month: 2 GB × 730 h × $0.0106 = **$15.48** (Frankfurt: $22.19).
- That is the whole fleet's memory cost if every node shares one instance. The worst case is one instance per node, or $15.48 each. Five nodes therefore cost between $15 and $77.
- Reconnecting costs little: a node makes 8,760 connections a month at 300 s, or 3,285 at 800 s. Long polls held for 50 s make 52,560, about $0.17 per node.

### Polling

Assumptions, not measurements: 5 ms of CPU, 50 ms total and 2 KB transferred per poll, with no instance sharing. That gives $3.49 per million polls, mostly CDN requests ($2.00) and invocations ($0.60).

| Interval | Polls per node | Washington, D.C. | Frankfurt | Nodes before one shared held instance is cheaper |
|---|---|---|---|---|
| 5 s | 525,600 | $1.84 | $2.26 | 9 |
| 10 s | 262,800 | $0.92 | $1.13 | 17 |
| 15 s | 175,200 | $0.61 | $0.75 | 26 |
| 30 s | 87,600 | $0.31 | $0.38 | 51 |
| 60 s | 43,800 | $0.15 | $0.19 | 102 |

The last column is for Washington, D.C., and assumes all held connections share one instance, the best case for holding.

Pro also offers [Flat Rate CDN](https://vercel.com/docs/pricing/flat-rate-cdn), whose included tier covers 1 million CDN requests and 1 TB a month. That is about 3 nodes at 10 s, or 11 at 30 s. The next tier, $20, covers 10 million. Within a tier, a million polls costs about $1.19.

For the first managed customer, with a few Macs, polling costs a few dollars at most and falls inside the Pro credit.

## How an action reaches the right connection

Each connection [stays on the instance that accepted it](https://vercel.com/docs/functions/websockets), and a reconnect can reach a different one. Vercel's advice is to share state through an external store; its examples use Redis. With only Postgres there are two ways:

| | Check a table | `LISTEN/NOTIFY` |
|---|---|---|
| Delay | Up to the check interval | [Under a second](https://neon.com/docs/compute/functions/websockets) |
| Database connection | Pooled | One direct connection per instance |
| If the listener is away | Nothing lost: the row is still there | The notification is lost |
| On ordinary Postgres | Works | Works |

- One check per instance can serve all its nodes, so database load grows with instances rather than nodes. Neon recommends [this pattern](https://neon.com/docs/compute/functions/websockets#poll-postgres-default) by default for its own functions.
- Checking for "id greater than the last one seen" [can skip rows that commit out of order](https://neon.com/docs/compute/functions/websockets#poll-postgres-default). Selecting this node's unfinished actions avoids that (**inference**).
- Postgres clears a session's listeners [when the session ends](https://www.postgresql.org/docs/current/sql-listen.html), and advises starting to listen first, then reading the table. Payloads must be [under 8,000 bytes](https://www.postgresql.org/docs/current/sql-notify.html), so send an ID and keep the action in a row.
- **Inference:** `NOTIFY` can only be a hint. The table must be the truth, and each action needs an acknowledgement from the node and must be safe to receive twice.
- **Inference:** Vercel [pauses an instance](https://vercel.com/docs/functions/usage-and-pricing#how-pricing-works) after its last request, so a listener kept between requests may be dead on resume. Open it while nodes are connected and re-check the table afterwards.

## Neon

### Connections

- **Pooled connections** go through PgBouncer in transaction mode, accept [up to 10,000 clients](https://neon.com/docs/connect/connection-pooling), and [do not support `LISTEN`](https://neon.com/docs/connect/connection-pooling#connection-pooling-in-transaction-mode), session advisory locks or session `SET`.
- **Sending is different.** Neon's docs list `LISTEN/NOTIFY` together as unsupported when pooled, but PgBouncer's own table [allows `NOTIFY`](https://www.pgbouncer.org/features.html) in transaction mode, and [Neon's example](https://neon.com/docs/compute/functions/websockets#listennotify-lowest-latency-always-on-compute-only) sends through a pool. Only the listener needs a direct connection.
- **Direct connections** are few: about [105 on the smallest compute](https://neon.com/docs/connect/connection-pooling#connection-limits) (0.25 CU). One per instance is affordable; one per node is not a sound plan.
- **A held node connection need not hold a database connection.** Take one from the pool for each query and give it back.
- On Vercel, Neon recommends an ordinary Postgres driver over TCP [with a pool](https://neon.com/docs/guides/vercel-connection-methods#our-recommendation), plus Vercel's `attachDatabasePool` to close idle connections before an instance is paused. That call is Vercel-specific but small; the driver is portable. Neon's own HTTP driver is not needed.

### Staying awake

- Neon suspends the database after [5 minutes without active queries](https://neon.com/docs/introduction/compute-lifecycle) and wakes it in a few hundred milliseconds. Launch can turn this off; Scale can also change the delay.
- **Inference:** any node that reaches the database more often than every 5 minutes keeps it awake all month. The smallest compute then uses 182.5 CU-hours: **$19.35** on Launch or **$40.52** on Scale at [current rates](https://neon.com/docs/introduction/plans). The Free plan's 100 CU-hours would run out. The whole fleet shares this cost.
- `LISTEN` needs an always-on database. Neon warns that an idle listener [does not count as activity](https://neon.com/docs/compute/functions/websockets#listennotify-lowest-latency-always-on-compute-only): the database suspends and the listener is silently dropped. Its [cost guide](https://neon.com/docs/introduction/cost-optimization) says long-lived connections can prevent suspension, so the docs are not fully consistent. Turning suspension off avoids the question.
- An always-on database should be [restarted about weekly](https://neon.com/docs/guides/scale-to-zero-guide) to pick up updates, which drops connections.

## Scheduled and background work

| Option | What it allows | Portable? |
|---|---|---|
| [Cron Jobs](https://vercel.com/docs/schedules/cron-jobs/usage-and-pricing) | Once a minute on Pro, once a day on Hobby. Now called legacy, to be moved to Schedules. Runs [can be missed or repeated, and failures are not retried](https://vercel.com/docs/schedules/cron-jobs/manage-cron-jobs) | The endpoint is; the trigger is not |
| [Schedules](https://vercel.com/docs/schedules/limits) (beta) | Once a minute on Pro, with up to a minute of random delay; every 15 minutes on Hobby | No |
| [Queues](https://vercel.com/docs/queues) (beta) | At-least-once delivery, from [$0.60 per million operations](https://vercel.com/docs/queues/pricing) | No: a Vercel service |
| [Daemons](https://vercel.com/docs/daemons) (public beta) | An always-on container. It [accepts no inbound traffic](https://vercel.com/docs/daemons/limits#unsupported-features), so nodes cannot connect to it | Mostly: it is your own container |
| [`waitUntil`](https://vercel.com/docs/functions/functions-api-reference/vercel-functions-package#waituntil) | Work after a response, within the same maximum duration | The call is Vercel's; a server can just carry on |
| [Workflow SDK](https://workflow-sdk.dev/docs/deploying) | Durable multi-step work. The SDK is open source and has a Postgres backend | Yes, on paper; not tested here |
| [`pg_cron`](https://neon.com/docs/extensions/pg_cron) | Jobs inside Postgres; on Neon, only while the database is awake | Only where the customer's Postgres has the extension |

- **Scheduling is too slow to deliver actions.** One minute is the fastest, plus random delay. Use it for tidying up.
- The smallest Daemon (1 GB) would cost about $7.74 a month before CPU. It can run background jobs, but cannot replace the instances holding node connections.
- **The portable pattern:** a protected HTTP endpoint that is safe to run twice, called by Vercel's scheduler in managed and by a timer or cron when self-hosted.
- **Inference:** spotting an offline node needs no job. Compare its last contact with the current time when showing it. Only alerts need a schedule.

## Running the same code on a customer's server

**Depends on Vercel or Neon alone:**

- Vercel Queues, Schedules, Cron triggers and `supportsCancellation`.
- `upgradeWebSocket()` from `@vercel/functions`, which [only works on Vercel](https://vercel.com/docs/functions/functions-api-reference/vercel-functions-package#upgradewebsocket).
- [Neon Functions](https://neon.com/docs/compute/functions/reference/runtime-limits), which can hold connections without a fixed duration but default to 100 concurrent invocations per account.

**What to watch for elsewhere:**

- **WebSockets and Next.js.** Next.js [has no API for WebSocket upgrades](https://vercel.com/docs/functions/websockets#next.js). The portable route is a server built on Node's HTTP server with the `ws` package, or a framework with its own support, such as Hono or Nitro. Next.js itself would need a separate or [custom server](https://nextjs.org/docs/app/guides/custom-server). This matters to whichever ticket picks the framework.
- **Reverse proxies.** nginx closes a proxied connection after [60 s without data](https://nginx.org/en/docs/http/websocket.html) by default, and needs explicit WebSocket headers. Streaming through it needs [buffering turned off](https://nextjs.org/docs/app/guides/self-hosting). A long poll under 60 s works with nginx's defaults.
- **No forced limit.** A customer's server need not close connections, so test reconnecting on purpose.
- **Redis** would solve sharing between instances, but adds something every self-hosted customer must run.
- **The node side.** runintosh is written in Go, whose standard library covers polling, long polling and SSE. WebSockets would need [a third-party package](https://pkg.go.dev/golang.org/x/net/websocket).

## Trade-offs

- **Polling** is the simplest and the easiest to run anywhere, with a predictable cost. It delivers in seconds, and its cost grows with every node.
- **Long polling** gives near-instant delivery over the same request, with only a hold time added on the server. Its cost depends on how Vercel shares instances.
- **SSE** costs the same to hold and saves reconnects, but needs heartbeats, resuming, and a second channel for replies.
- **WebSockets** suit frequent two-way traffic, such as live logs. The first release's fixed list of actions does not need that, and they bring the most framework and proxy work.

Polling and long polling can share one endpoint, with the server choosing how long to hold and the node being told when to ask next. That lets managed and self-hosted orchestrators tune speed and cost without updating nodes.

## Unconfirmed

1. How many held connections Vercel puts on one instance, and so the real cost of holding.
2. Whether Vercel has a fixed idle timeout for streams and WebSockets, and whether its HTTP/2 pings apply below 800 s.
3. The CPU, time and bytes per poll assumed above.
4. Whether an idle `LISTEN` connection ever keeps Neon awake.
5. Actual delivery times.

A small deployment with 5 to 20 simulated nodes, left running for a day, would settle most of these.
