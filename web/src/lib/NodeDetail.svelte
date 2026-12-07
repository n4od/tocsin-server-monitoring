<script>
  import Chart from "./Chart.svelte";
  import StatusPill from "./StatusPill.svelte";
  import Meter from "./Meter.svelte";
  import TokenReveal from "./TokenReveal.svelte";
  import { api, loadSeries as fetchSeries, RANGES } from "./api.js";
  import {
    ago,
    alignTo,
    bytes,
    clock,
    num,
    pct,
    rate,
    uptime,
  } from "./format.js";

  let { name, fleetNode = null, onRemoved = () => {} } = $props();

  let range = $state("6h");
  let iface = $state("");
  let device = $state("");
  let detail = $state(null);
  let series = $state(null);
  let loading = $state(true);
  let error = $state("");

  const PALETTE = ["#4dd8b0", "#60a5fa", "#f0b429", "#f472b6", "#a78bfa", "#34d399"];

  $effect(() => {
    const target = name;
    const selectedRange = range;
    let cancelled = false;

    async function fetchAll(initial) {
      if (initial) {
        loading = true;
        error = "";
      }
      try {
        const [node, history] = await Promise.all([
          api.node(target),
          fetchSeries(target, selectedRange),
        ]);
        if (cancelled) return;
        detail = node;
        series = history;
        error = "";
      } catch (err) {
        if (!cancelled && initial) {
          error = err.message || "could not load node";
          detail = null;
          series = null;
        }
      } finally {
        if (!cancelled && initial) loading = false;
      }
    }

    fetchAll(true);
    const timer = setInterval(() => fetchAll(false), 15000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  });

  const node = $derived(detail ?? fleetNode);
  const points = $derived(series?.points ?? []);
  const latest = $derived(node?.latest ?? null);
  const resolution = $derived(series?.resolution ?? "raw");

  const memPercent = $derived(
    latest && latest.mem_total ? (latest.mem_used / latest.mem_total) * 100 : 0,
  );
  const swapPercent = $derived(
    latest && latest.swap_total ? (latest.swap_used / latest.swap_total) * 100 : 0,
  );

  function tone(value) {
    if (value >= 90) return "bad";
    if (value >= 70) return "warn";
    return "accent";
  }

  const cpuData = $derived.by(() => {
    if (!points.length) return null;
    const xs = points.map((p) => p.ts);
    const rows = [xs, points.map((p) => p.cpu_pct)];
    if (resolution !== "raw") rows.push(points.map((p) => p.cpu_pct_max ?? p.cpu_pct));
    return rows;
  });
  const cpuSeries = $derived([
    { label: "cpu", color: PALETTE[0], fill: "rgba(77,216,176,0.10)", format: (v) => pct(v) },
    ...(resolution !== "raw"
      ? [{ label: "peak", color: PALETTE[2], width: 1.1, format: (v) => pct(v) }]
      : []),
  ]);

  const memData = $derived.by(() => {
    if (!points.length) return null;
    const xs = points.map((p) => p.ts);
    return [xs, points.map((p) => (p.mem_total ? (p.mem_used / p.mem_total) * 100 : 0))];
  });
  const memSeries = $derived([
    { label: "used", color: PALETTE[1], fill: "rgba(96,165,250,0.10)", format: (v) => pct(v) },
  ]);

  const loadData = $derived.by(() => {
    if (!points.length) return null;
    const xs = points.map((p) => p.ts);
    const rows = [
      xs,
      points.map((p) => p.load1),
      points.map((p) => p.load5),
      points.map((p) => p.load15),
    ];
    return rows;
  });
  const loadChartSeries = $derived([
    { label: "1m", color: PALETTE[0], format: (v) => num(v) },
    { label: "5m", color: PALETTE[1], width: 1.2, format: (v) => num(v) },
    { label: "15m", color: PALETTE[2], width: 1.2, format: (v) => num(v) },
  ]);

  const interfaces = $derived(series?.networks ?? []);
  const activeIface = $derived(
    iface && interfaces.some((n) => n.interface === iface)
      ? iface
      : (interfaces[0]?.interface ?? ""),
  );
  const net = $derived(interfaces.find((n) => n.interface === activeIface) ?? null);
  const netData = $derived.by(() => {
    if (!net || !points.length) return null;
    const xs = points.map((p) => p.ts);
    return [
      xs,
      alignTo(xs, net.points, (p) => p.rx_bps ?? 0),
      alignTo(xs, net.points, (p) => p.tx_bps ?? 0),
    ];
  });
  const netSeries = $derived([
    { label: "rx", color: PALETTE[0], fill: "rgba(77,216,176,0.08)", format: (v) => rate(v) },
    { label: "tx", color: PALETTE[3], format: (v) => rate(v) },
  ]);

  const devices = $derived(series?.disk_io ?? []);
  const activeDevice = $derived(
    device && devices.some((d) => d.device === device)
      ? device
      : (devices[0]?.device ?? ""),
  );
  const blockDev = $derived(devices.find((d) => d.device === activeDevice) ?? null);
  const ioData = $derived.by(() => {
    if (!blockDev || !points.length) return null;
    const xs = points.map((p) => p.ts);
    return [
      xs,
      alignTo(xs, blockDev.points, (p) => p.read_bps ?? 0),
      alignTo(xs, blockDev.points, (p) => p.write_bps ?? 0),
    ];
  });
  const ioSeries = $derived([
    { label: "read", color: PALETTE[1], fill: "rgba(96,165,250,0.08)", format: (v) => rate(v) },
    { label: "write", color: PALETTE[2], format: (v) => rate(v) },
  ]);

  const mounts = $derived(series?.disks ?? []);
  const diskData = $derived.by(() => {
    if (!mounts.length || !points.length) return null;
    const xs = points.map((p) => p.ts);
    return [
      xs,
      ...mounts.map((m) => alignTo(xs, m.points, (p) => p.used_pct ?? 0)),
    ];
  });
  const diskSeries = $derived(
    mounts.map((m, i) => ({
      label: m.mount,
      color: PALETTE[i % PALETTE.length],
      width: 1.4,
      format: (v) => pct(v),
    })),
  );

  function last(pointList) {
    return pointList && pointList.length ? pointList[pointList.length - 1] : null;
  }

  let rotating = $state(false);
  let removing = $state(false);
  let confirmRemove = $state(false);
  let actionError = $state("");
  let tokenResult = $state(null);

  async function rotateToken() {
    if (!node || rotating) return;
    rotating = true;
    actionError = "";
    try {
      tokenResult = await api.rotateToken(node.id);
    } catch (err) {
      actionError = err.message || "could not rotate token";
    } finally {
      rotating = false;
    }
  }

  async function removeNode() {
    if (!node || removing) return;
    removing = true;
    actionError = "";
    try {
      await api.removeNode(node.id);
      onRemoved();
    } catch (err) {
      actionError = err.message || "could not remove node";
      removing = false;
    }
  }
</script>

<section class="space-y-5">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="flex items-center gap-3">
      <a
        href="#/"
        class="rounded-lg border border-slate-800 bg-slate-900/60 px-2.5 py-1.5 font-mono text-xs text-slate-400 transition hover:border-slate-700 hover:text-slate-200"
      >
        ← fleet
      </a>
      <div>
        <h1 class="font-mono text-xl font-semibold text-slate-100">{name}</h1>
        <p class="text-xs text-slate-500">
          {node?.hostname || "unknown host"}
          {#if node?.os}· {node.os}{/if}
          {#if node?.arch}· {node.arch}{/if}
          {#if node?.agent_version}· agent {node.agent_version}{/if}
        </p>
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      {#if node}
        <StatusPill status={node.status} live={true} />
        <span class="font-mono text-[11px] text-slate-500">seen {ago(node.last_seen_at)}</span>
        <button
          type="button"
          onclick={rotateToken}
          disabled={rotating}
          class="rounded-lg border border-slate-800 bg-slate-900/60 px-2.5 py-1 font-mono text-xs text-slate-400 transition hover:border-slate-700 hover:text-slate-200 disabled:opacity-50"
        >
          {rotating ? "rotating…" : "rotate token"}
        </button>
        <button
          type="button"
          onclick={() => (confirmRemove = true)}
          class="rounded-lg border border-slate-800 bg-slate-900/60 px-2.5 py-1 font-mono text-xs text-slate-500 transition hover:border-rose-500/40 hover:text-rose-300"
        >
          remove
        </button>
      {/if}
    </div>
  </div>

  {#if actionError}
    <div class="rounded-xl border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-sm text-rose-300">
      {actionError}
    </div>
  {/if}

  {#if confirmRemove && node}
    <div class="rounded-xl border border-rose-500/40 bg-rose-500/10 p-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 class="text-sm font-semibold text-rose-200">Remove {node.name}?</h2>
          <p class="mt-1 text-xs text-rose-300/80">
            This deletes the node and all of its history. The agent token stops working immediately.
          </p>
        </div>
        <div class="flex gap-2">
          <button
            type="button"
            onclick={() => (confirmRemove = false)}
            class="rounded-lg border border-slate-700 px-2.5 py-1 font-mono text-xs text-slate-400 hover:text-slate-200"
          >
            cancel
          </button>
          <button
            type="button"
            onclick={removeNode}
            disabled={removing}
            class="rounded-lg border border-rose-500/40 bg-rose-500/15 px-2.5 py-1 font-mono text-xs text-rose-300 hover:bg-rose-500/20 disabled:opacity-50"
          >
            {removing ? "removing…" : "remove node"}
          </button>
        </div>
      </div>
    </div>
  {/if}

  <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-800/80 bg-slate-900/40 px-3 py-2">
    <div class="flex flex-wrap gap-1">
      {#each RANGES as r (r.id)}
        <button
          type="button"
          onclick={() => (range = r.id)}
          class="rounded-md px-2.5 py-1 font-mono text-xs transition {range === r.id
            ? 'bg-emerald-500/15 text-emerald-300'
            : 'text-slate-500 hover:bg-slate-800/70 hover:text-slate-300'}"
        >
          {r.label}
        </button>
      {/each}
    </div>
    <div class="flex items-center gap-3 font-mono text-[11px] text-slate-500">
      <span class="rounded border border-slate-800 px-1.5 py-0.5">{resolution}</span>
      <span>{points.length} points</span>
      {#if loading}<span class="text-emerald-400">loading…</span>{/if}
    </div>
  </div>

  {#if error}
    <div class="rounded-xl border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-sm text-rose-300">
      {error}
    </div>
  {/if}

  {#if latest}
    <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <Meter
        label="CPU"
        value={pct(latest.cpu_pct)}
        sub="total across cores"
        percent={latest.cpu_pct}
        tone={tone(latest.cpu_pct)}
      />
      <Meter
        label="Memory"
        value={pct(memPercent)}
        sub="{bytes(latest.mem_used)} / {bytes(latest.mem_total)}"
        percent={memPercent}
        tone={tone(memPercent)}
      />
      <Meter
        label="Load (1m)"
        value={num(latest.load1)}
        sub="5m {num(latest.load5)} · 15m {num(latest.load15)}"
      />
      <Meter
        label="Uptime"
        value={uptime(latest.uptime_seconds)}
        sub="swap {pct(swapPercent)} of {bytes(latest.swap_total)}"
      />
    </div>
  {:else if !loading}
    <div class="rounded-xl border border-dashed border-slate-700 bg-slate-900/30 px-4 py-8 text-center text-sm text-slate-500">
      This node has no samples yet.
    </div>
  {/if}

  <div class="grid gap-4 xl:grid-cols-2">
    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-baseline justify-between">
        <h2 class="text-sm font-semibold text-slate-200">CPU</h2>
        <span class="font-mono text-[11px] text-slate-500">percent</span>
      </div>
      <Chart data={cpuData} series={cpuSeries} key="cpu" yFormat={(v) => pct(v, 0)} />
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-baseline justify-between">
        <h2 class="text-sm font-semibold text-slate-200">Memory</h2>
        <span class="font-mono text-[11px] text-slate-500">used %</span>
      </div>
      <Chart data={memData} series={memSeries} key="mem" yFormat={(v) => pct(v, 0)} />
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-baseline justify-between">
        <h2 class="text-sm font-semibold text-slate-200">Load average</h2>
        <span class="font-mono text-[11px] text-slate-500">run queue</span>
      </div>
      <Chart data={loadData} series={loadChartSeries} key="load" yFormat={(v) => num(v, 1)} />
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-center justify-between gap-3">
        <h2 class="text-sm font-semibold text-slate-200">Network</h2>
        {#if interfaces.length > 1}
          <select
            bind:value={iface}
            class="rounded-md border border-slate-800 bg-slate-950/70 px-2 py-1 font-mono text-[11px] text-slate-300 outline-none focus:border-emerald-500/50"
          >
            {#each interfaces as n (n.interface)}
              <option value={n.interface}>{n.interface}</option>
            {/each}
          </select>
        {:else if activeIface}
          <span class="font-mono text-[11px] text-slate-500">{activeIface}</span>
        {/if}
      </div>
      <Chart data={netData} series={netSeries} key="net-{activeIface}" yFormat={(v) => rate(v)} />
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-center justify-between gap-3">
        <h2 class="text-sm font-semibold text-slate-200">Disk throughput</h2>
        {#if devices.length > 1}
          <select
            bind:value={device}
            class="rounded-md border border-slate-800 bg-slate-950/70 px-2 py-1 font-mono text-[11px] text-slate-300 outline-none focus:border-emerald-500/50"
          >
            {#each devices as d (d.device)}
              <option value={d.device}>{d.device}</option>
            {/each}
          </select>
        {:else if activeDevice}
          <span class="font-mono text-[11px] text-slate-500">{activeDevice}</span>
        {/if}
      </div>
      <Chart data={ioData} series={ioSeries} key="io-{activeDevice}" yFormat={(v) => rate(v)} />
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="mb-2 flex items-baseline justify-between">
        <h2 class="text-sm font-semibold text-slate-200">Filesystem usage</h2>
        <span class="font-mono text-[11px] text-slate-500">percent</span>
      </div>
      <Chart data={diskData} series={diskSeries} key="disks" yFormat={(v) => pct(v, 0)} />
    </article>
  </div>

  <div class="grid gap-4 xl:grid-cols-2">
    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <h2 class="mb-3 text-sm font-semibold text-slate-200">Filesystems</h2>
      {#if mounts.length}
        <div class="space-y-2.5">
          {#each mounts as m (m.mount)}
            {@const p = last(m.points)}
            <div class="flex items-center gap-3">
              <span class="w-32 shrink-0 truncate font-mono text-xs text-slate-300">{m.mount}</span>
              <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-slate-800">
                <span
                  class="block h-full rounded-full {p && p.used_pct >= 90
                    ? 'bg-rose-400'
                    : p && p.used_pct >= 70
                      ? 'bg-amber-400'
                      : 'bg-emerald-400'}"
                  style="width: {p ? p.used_pct : 0}%"
                ></span>
              </div>
              <span class="w-24 shrink-0 text-right font-mono text-[11px] text-slate-500">
                {p ? `${pct(p.used_pct)} · ${bytes(p.total)}` : "—"}
              </span>
            </div>
          {/each}
        </div>
      {:else}
        <p class="text-xs text-slate-500">No filesystem samples.</p>
      {/if}
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <h2 class="mb-3 text-sm font-semibold text-slate-200">Interfaces</h2>
      {#if interfaces.length}
        <div class="overflow-x-auto">
          <table class="w-full border-collapse text-left">
            <thead>
              <tr class="border-b border-slate-800">
                <th class="pb-2 pr-3 text-[10px] font-medium uppercase tracking-wider text-slate-500">iface</th>
                <th class="pb-2 pr-3 text-right text-[10px] font-medium uppercase tracking-wider text-slate-500">rx</th>
                <th class="pb-2 text-right text-[10px] font-medium uppercase tracking-wider text-slate-500">tx</th>
              </tr>
            </thead>
            <tbody>
              {#each interfaces as n (n.interface)}
                {@const p = last(n.points)}
                <tr class="border-b border-slate-800/50 last:border-0">
                  <td class="py-2 pr-3 font-mono text-xs text-slate-300">{n.interface}</td>
                  <td class="py-2 pr-3 text-right font-mono text-[11px] text-emerald-300">{p ? rate(p.rx_bps ?? 0) : "—"}</td>
                  <td class="py-2 text-right font-mono text-[11px] text-slate-400">{p ? rate(p.tx_bps ?? 0) : "—"}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {:else}
        <p class="text-xs text-slate-500">No interface samples.</p>
      {/if}
      <div class="mt-4 border-t border-slate-800/60 pt-3 font-mono text-[11px] text-slate-500">
        last sample {latest ? clock(latest.ts) : "—"}
      </div>
    </article>
  </div>

  {#if tokenResult}
    <TokenReveal
      title={`New token for ${tokenResult.node.name}`}
      token={tokenResult.token}
      config={tokenResult.config}
      note="The previous token is now revoked. Restart the agent with this configuration."
      onClose={() => (tokenResult = null)}
    />
  {/if}
</section>
