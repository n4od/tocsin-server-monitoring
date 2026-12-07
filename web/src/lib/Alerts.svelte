<script>
  import { onMount } from "svelte";
  import { api } from "./api.js";
  import { ago, clock } from "./format.js";
  import AlertRules from "./AlertRules.svelte";
  import AlertChannels from "./AlertChannels.svelte";
  import AlertMaintenance from "./AlertMaintenance.svelte";

  let { nodes = [], onCountsChanged = () => {} } = $props();

  let tab = $state("incidents");

  let incidents = $state([]);
  let filter = $state("open");
  let loading = $state(false);
  let error = $state("");
  let expanded = $state(null);
  let detail = $state(null);
  let detailBusy = $state(false);
  let busyID = $state("");

  const tabs = [
    { id: "incidents", label: "incidents" },
    { id: "rules", label: "rules" },
    { id: "channels", label: "channels" },
    { id: "maintenance", label: "maintenance" },
  ];

  const severityTone = {
    critical: "border-rose-500/40 bg-rose-500/10 text-rose-300",
    warning: "border-amber-500/40 bg-amber-500/10 text-amber-300",
    info: "border-sky-500/40 bg-sky-500/10 text-sky-300",
  };
  const statusTone = {
    open: "border-rose-500/40 bg-rose-500/10 text-rose-300",
    acknowledged: "border-amber-500/40 bg-amber-500/10 text-amber-300",
    resolved: "border-emerald-500/40 bg-emerald-500/10 text-emerald-300",
  };

  const shown = $derived(
    filter === "all"
      ? incidents
      : filter === "resolved"
        ? incidents.filter((i) => i.status === "resolved")
        : incidents.filter((i) => i.status !== "resolved"),
  );

  async function loadIncidents() {
    loading = true;
    error = "";
    try {
      const data = await api.incidents("all");
      incidents = data.incidents ?? [];
    } catch (err) {
      error = err.message || "could not load incidents";
    } finally {
      loading = false;
    }
  }

  async function act(inc, action) {
    busyID = inc.id;
    try {
      if (action === "ack") await api.ackIncident(inc.id);
      else await api.resolveIncident(inc.id);
      await loadIncidents();
      if (expanded === inc.id) {
        detail = await api.incident(inc.id);
      }
      await refreshCounts();
    } catch (err) {
      error = err.message || "action failed";
    } finally {
      busyID = "";
    }
  }

  async function openDetail(id) {
    if (expanded === id) {
      expanded = null;
      detail = null;
      return;
    }
    expanded = id;
    detailBusy = true;
    detail = null;
    try {
      detail = await api.incident(id);
    } catch (err) {
      error = err.message || "could not load incident";
    } finally {
      detailBusy = false;
    }
  }

  async function refreshCounts() {
    try {
      const data = await api.alertSummary();
      onCountsChanged(data);
    } catch {
      /* nav badge is best effort */
    }
  }

  onMount(async () => {
    await loadIncidents();
    await refreshCounts();
  });
</script>

<section class="space-y-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-semibold tracking-tight text-slate-100">Alerts &amp; incidents</h1>
      <p class="mt-2 max-w-2xl text-sm text-slate-400">
        Threshold rules, quiet-hours-aware delivery and a timeline for every
        page that fired.
      </p>
    </div>
    <nav class="flex items-center gap-1 rounded-lg border border-slate-800/80 bg-slate-900/50 p-1">
      {#each tabs as t (t.id)}
        <button
          type="button"
          onclick={() => (tab = t.id)}
          class="rounded-md px-2.5 py-1 font-mono text-[11px] transition {tab === t.id
            ? 'bg-slate-800 text-slate-200'
            : 'text-slate-500 hover:text-slate-300'}"
        >
          {t.label}
        </button>
      {/each}
    </nav>
  </div>

  {#if tab === "incidents"}
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-1">
        {#each ["open", "resolved", "all"] as f (f)}
          <button
            type="button"
            onclick={() => (filter = f)}
            class="rounded-md px-2 py-1 font-mono text-[11px] transition {filter === f
              ? 'bg-slate-800 text-slate-200'
              : 'text-slate-500 hover:text-slate-300'}"
          >
            {f}
          </button>
        {/each}
      </div>
      <button
        type="button"
        onclick={loadIncidents}
        class="rounded-lg border border-slate-800 px-2.5 py-1 font-mono text-[11px] text-slate-500 transition hover:text-slate-300"
      >
        refresh
      </button>
    </div>

    {#if error}
      <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">{error}</div>
    {/if}

    {#if loading}
      <div class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-8 text-center font-mono text-sm text-slate-500">
        loading incidents…
      </div>
    {:else if shown.length === 0}
      <div class="rounded-xl border border-dashed border-slate-700 bg-slate-900/30 p-10 text-center">
        <h3 class="text-base font-semibold text-slate-200">Nothing to page anyone about</h3>
        <p class="mx-auto mt-2 max-w-md text-sm text-slate-500">
          Incidents appear here when a rule stays above its threshold for the
          configured window.
        </p>
      </div>
    {:else}
      <div class="space-y-3">
        {#each shown as inc (inc.id)}
          <article class="rounded-xl border border-slate-800/80 bg-slate-900/40">
            <div class="flex flex-wrap items-start justify-between gap-3 p-4">
              <button type="button" class="min-w-0 flex-1 text-left" onclick={() => openDetail(inc.id)}>
                <div class="flex flex-wrap items-center gap-2">
                  <span class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {severityTone[inc.severity] ?? severityTone.info}">
                    {inc.severity}
                  </span>
                  <span class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {statusTone[inc.status] ?? statusTone.open}">
                    {inc.status}
                  </span>
                  <h3 class="truncate font-mono text-sm font-semibold text-slate-100">{inc.title}</h3>
                </div>
                <p class="mt-1.5 text-sm text-slate-400">{inc.summary}</p>
                <div class="mt-2 flex flex-wrap gap-x-3 gap-y-1 font-mono text-[11px] text-slate-500">
                  {#if inc.node_name}<span>node {inc.node_name}</span>{/if}
                  {#if inc.metric}<span>metric {inc.metric}</span>{/if}
                  <span>started {ago(inc.started_at)}</span>
                  {#if inc.acknowledged_by}<span>ack by {inc.acknowledged_by}</span>{/if}
                  {#if inc.resolved_at}<span>resolved {ago(inc.resolved_at)}</span>{/if}
                </div>
              </button>

              <div class="flex shrink-0 items-center gap-2">
                {#if inc.status === "open"}
                  <button
                    type="button"
                    disabled={busyID === inc.id}
                    onclick={() => act(inc, "ack")}
                    class="rounded-lg border border-amber-500/30 bg-amber-500/10 px-2.5 py-1 font-mono text-[11px] text-amber-300 transition hover:bg-amber-500/20 disabled:opacity-50"
                  >
                    ack
                  </button>
                {/if}
                {#if inc.status !== "resolved"}
                  <button
                    type="button"
                    disabled={busyID === inc.id}
                    onclick={() => act(inc, "resolve")}
                    class="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1 font-mono text-[11px] text-emerald-300 transition hover:bg-emerald-500/20 disabled:opacity-50"
                  >
                    resolve
                  </button>
                {/if}
              </div>
            </div>

            {#if expanded === inc.id}
              <div class="border-t border-slate-800/70 px-4 py-3">
                {#if detailBusy}
                  <p class="font-mono text-[11px] text-slate-500">loading timeline…</p>
                {:else if detail}
                  <div class="grid gap-4 md:grid-cols-2">
                    <div>
                      <h4 class="mb-2 text-[11px] uppercase tracking-wider text-slate-500">Timeline</h4>
                      <ol class="space-y-2">
                        {#each detail.events ?? [] as ev (ev.id)}
                          <li class="flex gap-2 font-mono text-[11px] text-slate-400">
                            <span class="shrink-0 text-slate-600">{clock(ev.created_at)}</span>
                            <span class="text-slate-300">{ev.kind}</span>
                            <span class="truncate text-slate-500">{ev.detail}</span>
                          </li>
                        {/each}
                      </ol>
                    </div>
                    <div>
                      <h4 class="mb-2 text-[11px] uppercase tracking-wider text-slate-500">Snapshot</h4>
                      {#if detail.snapshot?.sample}
                        <dl class="grid grid-cols-2 gap-x-3 gap-y-1 font-mono text-[11px] text-slate-400">
                          <dt class="text-slate-500">cpu</dt>
                          <dd>{Number(detail.snapshot.sample.cpu_pct).toFixed(1)}%</dd>
                          <dt class="text-slate-500">load1</dt>
                          <dd>{Number(detail.snapshot.sample.load1).toFixed(2)}</dd>
                          <dt class="text-slate-500">mem</dt>
                          <dd>{Number(detail.snapshot.sample.mem_used).toLocaleString()} B</dd>
                        </dl>
                      {:else}
                        <p class="font-mono text-[11px] text-slate-600">no snapshot captured</p>
                      {/if}
                      {#if detail.snapshot?.processes?.length}
                        <h4 class="mb-2 mt-3 text-[11px] uppercase tracking-wider text-slate-500">Top processes</h4>
                        <ul class="space-y-1 font-mono text-[11px] text-slate-400">
                          {#each detail.snapshot.processes.slice(0, 5) as p (p.pid)}
                            <li class="flex justify-between gap-3">
                              <span class="truncate">{p.name} <span class="text-slate-600">#{p.pid}</span></span>
                              <span class="shrink-0 text-slate-500">{Number(p.cpu_pct).toFixed(1)}%</span>
                            </li>
                          {/each}
                        </ul>
                      {/if}
                    </div>
                  </div>
                {/if}
              </div>
            {/if}
          </article>
        {/each}
      </div>
    {/if}
  {:else if tab === "rules"}
    <AlertRules {nodes} />
  {:else if tab === "channels"}
    <AlertChannels />
  {:else}
    <AlertMaintenance {nodes} />
  {/if}
</section>
