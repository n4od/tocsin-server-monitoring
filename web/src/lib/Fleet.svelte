<script>
  import StatusPill from "./StatusPill.svelte";
  import Meter from "./Meter.svelte";
  import EnrollNode from "./EnrollNode.svelte";
  import { ago, bytes, clock, pct } from "./format.js";

  let { nodes = [], connected = false, onRefresh = () => {} } = $props();
  let enrolling = $state(false);

  const online = $derived(nodes.filter((n) => n.status === "online"));
  const withSamples = $derived(
    nodes.filter((n) => n.latest && Number.isFinite(n.latest.cpu_pct)),
  );
  const avgCPU = $derived(
    withSamples.length
      ? withSamples.reduce((sum, n) => sum + n.latest.cpu_pct, 0) / withSamples.length
      : 0,
  );
  const avgMem = $derived(
    withSamples.length
      ? withSamples.reduce(
          (sum, n) => sum + (n.latest.mem_total ? (n.latest.mem_used / n.latest.mem_total) * 100 : 0),
          0,
        ) / withSamples.length
      : 0,
  );
  const busiest = $derived(
    [...withSamples].sort((a, b) => b.latest.cpu_pct - a.latest.cpu_pct)[0] ?? null,
  );

  function tone(value) {
    if (value >= 90) return "bad";
    if (value >= 70) return "warn";
    return "accent";
  }

  function memPct(latest) {
    if (!latest || !latest.mem_total) return 0;
    return (latest.mem_used / latest.mem_total) * 100;
  }
</script>

<section class="space-y-6">
  <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
    <div class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <div class="text-[11px] uppercase tracking-wider text-slate-500">Fleet</div>
      <div class="mt-1 font-mono text-2xl font-semibold text-slate-100">
        {online.length}<span class="text-base text-slate-500">/{nodes.length}</span>
      </div>
      <div class="mt-1 text-xs text-slate-500">online now</div>
    </div>
    <div class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <div class="text-[11px] uppercase tracking-wider text-slate-500">Mean CPU</div>
      <div class="mt-1 font-mono text-2xl font-semibold text-slate-100">{pct(avgCPU)}</div>
      <div class="mt-1 text-xs text-slate-500">across reporting nodes</div>
    </div>
    <div class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <div class="text-[11px] uppercase tracking-wider text-slate-500">Mean memory</div>
      <div class="mt-1 font-mono text-2xl font-semibold text-slate-100">{pct(avgMem)}</div>
      <div class="mt-1 text-xs text-slate-500">used of total</div>
    </div>
    <div class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <div class="text-[11px] uppercase tracking-wider text-slate-500">Busiest node</div>
      <div class="mt-1 truncate font-mono text-lg font-semibold text-slate-100">
        {busiest ? busiest.name : "—"}
      </div>
      <div class="mt-1 text-xs text-slate-500">
        {busiest ? `${pct(busiest.latest.cpu_pct)} CPU` : "no samples yet"}
      </div>
    </div>
  </div>

  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-sm font-semibold tracking-wide text-slate-200">Nodes</h2>
    <div class="flex items-center gap-3">
      <span class="inline-flex items-center gap-2 font-mono text-[11px] text-slate-500">
        <span
          class="h-1.5 w-1.5 rounded-full {connected ? 'bg-emerald-400' : 'bg-amber-400'}"
          class:live-dot={connected}
        ></span>
        {connected ? "live" : "reconnecting"}
      </span>
      <button
        type="button"
        onclick={() => (enrolling = true)}
        class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 transition hover:bg-emerald-500/20"
      >
        + enrol node
      </button>
    </div>
  </div>

  {#if nodes.length === 0}
    <div class="rounded-xl border border-dashed border-slate-700 bg-slate-900/30 p-10 text-center">
      <h3 class="text-base font-semibold text-slate-200">No nodes registered yet</h3>
      <p class="mx-auto mt-2 max-w-md text-sm text-slate-500">
        Register a server on the hub, then point its agent at this instance.
      </p>
      <pre
        class="mx-auto mt-5 w-fit overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-4 py-3 text-left font-mono text-xs text-emerald-300">sudo -u tocsin tocsin node add web-1</pre>
      <button
        type="button"
        onclick={() => (enrolling = true)}
        class="mt-5 rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20"
      >
        or enrol a node here
      </button>
    </div>
  {:else}
    <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      {#each nodes as node (node.id)}
        <a
          href="#/n/{encodeURIComponent(node.name)}"
          class="group flex flex-col gap-4 rounded-xl border border-slate-800/80 bg-slate-900/40 p-4 transition hover:border-emerald-500/40 hover:bg-slate-900/70"
        >
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <h3 class="truncate font-mono text-sm font-semibold text-slate-100">
                  {node.name}
                </h3>
                {#if node.labels?.local === "true"}
                  <span class="rounded border border-slate-700 px-1.5 py-0.5 font-mono text-[9px] uppercase tracking-wider text-slate-500">
                    local
                  </span>
                {/if}
              </div>
              <p class="mt-0.5 truncate text-xs text-slate-500">
                {node.hostname || "unknown host"}
                {#if node.os}· {node.os}{/if}
                {#if node.arch}· {node.arch}{/if}
              </p>
            </div>
            <StatusPill status={node.status} live={true} />
          </div>

          {#if node.latest}
            <div class="grid grid-cols-2 gap-2.5">
              <Meter
                label="CPU"
                value={pct(node.latest.cpu_pct)}
                percent={node.latest.cpu_pct}
                tone={tone(node.latest.cpu_pct)}
              />
              <Meter
                label="Memory"
                value={pct(memPct(node.latest))}
                sub="{bytes(node.latest.mem_used)} / {bytes(node.latest.mem_total)}"
                percent={memPct(node.latest)}
                tone={tone(memPct(node.latest))}
              />
            </div>
            <div class="flex items-center justify-between border-t border-slate-800/70 pt-3 font-mono text-[11px] text-slate-500">
              <span>load {Number(node.latest.load1).toFixed(2)}</span>
              <span>{clock(node.latest.ts)}</span>
            </div>
          {:else}
            <div class="rounded-lg border border-slate-800 bg-slate-950/40 px-3 py-4 text-center text-xs text-slate-500">
              Waiting for the first report
            </div>
          {/if}

          <div class="flex items-center justify-between text-[11px] text-slate-600">
            <span>seen {ago(node.last_seen_at)}</span>
            <span class="text-emerald-400/0 transition group-hover:text-emerald-400/90">view →</span>
          </div>
        </a>
      {/each}
    </div>
  {/if}

  {#if enrolling}
    <EnrollNode
      onClose={() => (enrolling = false)}
      onCreated={() => onRefresh()}
    />
  {/if}
</section>
