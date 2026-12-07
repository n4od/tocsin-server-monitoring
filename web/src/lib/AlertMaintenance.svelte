<script>
  import { onMount } from "svelte";
  import { api } from "./api.js";
  import { clock } from "./format.js";

  let { nodes = [] } = $props();

  let windows = $state([]);
  let loading = $state(false);
  let error = $state("");
  let creating = $state(false);
  let saving = $state(false);
  let deleting = $state("");

  function toInput(unix) {
    const d = new Date(unix * 1000);
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function fromInput(value) {
    const ms = new Date(value).getTime();
    return Number.isFinite(ms) ? Math.floor(ms / 1000) : 0;
  }

  const now = Math.floor(Date.now() / 1000);
  const blank = () => ({
    name: "",
    starts: toInput(now),
    ends: toInput(now + 3600),
    scope: "global",
    node_id: "",
    labelsText: "",
  });

  let form = $state(blank());

  async function load() {
    loading = true;
    error = "";
    try {
      const data = await api.maintenance();
      windows = data.windows ?? [];
    } catch (err) {
      error = err.message || "could not load maintenance windows";
    } finally {
      loading = false;
    }
  }

  function parseLabels(text) {
    const out = {};
    for (const part of (text || "").split(",")) {
      const trimmed = part.trim();
      if (!trimmed) continue;
      const idx = trimmed.indexOf("=");
      if (idx <= 0) continue;
      out[trimmed.slice(0, idx).trim()] = trimmed.slice(idx + 1).trim();
    }
    return out;
  }

  async function save(event) {
    event.preventDefault();
    saving = true;
    error = "";
    try {
      await api.createMaintenance({
        name: form.name,
        starts_at: fromInput(form.starts),
        ends_at: fromInput(form.ends),
        scope: form.scope,
        node_id: form.node_id,
        labels: parseLabels(form.labelsText),
      });
      form = blank();
      creating = false;
      await load();
    } catch (err) {
      error = err.message || "could not create maintenance window";
    } finally {
      saving = false;
    }
  }

  async function remove(w) {
    deleting = w.id;
    error = "";
    try {
      await api.deleteMaintenance(w.id);
      await load();
    } catch (err) {
      error = err.message || "could not delete maintenance window";
    } finally {
      deleting = "";
    }
  }

  function windowState(w) {
    const t = Math.floor(Date.now() / 1000);
    if (w.ends_at <= t) return "expired";
    if (w.starts_at > t) return "scheduled";
    return "active";
  }

  function scopeLabel(w) {
    if (w.scope === "node") return `node ${w.node_id}`;
    if (w.scope === "label") {
      return Object.entries(w.labels ?? {})
        .map(([k, v]) => `${k}=${v}`)
        .join(", ");
    }
    return "fleet-wide";
  }

  onMount(load);
</script>

<section class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h2 class="text-sm font-semibold tracking-wide text-slate-200">Maintenance windows</h2>
      <p class="mt-1 text-xs text-slate-500">Incidents still open, but notifications are suppressed while a window is active.</p>
    </div>
    <button
      type="button"
      onclick={() => (creating = !creating)}
      class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 transition hover:bg-emerald-500/20"
    >
      + new window
    </button>
  </div>

  {#if error}
    <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">{error}</div>
  {/if}

  {#if creating}
    <form onsubmit={save} class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Name</span>
          <input bind:value={form.name} placeholder="kernel patching" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Starts</span>
          <input type="datetime-local" bind:value={form.starts} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Ends</span>
          <input type="datetime-local" bind:value={form.ends} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Scope</span>
          <select bind:value={form.scope} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
            <option value="global">fleet-wide</option>
            <option value="node">single node</option>
            <option value="label">node label</option>
          </select>
        </label>
        {#if form.scope === "node"}
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Node</span>
            <select bind:value={form.node_id} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
              <option value="">select a node</option>
              {#each nodes as n (n.id)}<option value={n.id}>{n.name}</option>{/each}
            </select>
          </label>
        {:else if form.scope === "label"}
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Labels (key=value)</span>
            <input bind:value={form.labelsText} placeholder="role=db" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
          </label>
        {/if}
      </div>
      <div class="mt-4 flex items-center justify-end gap-2">
        <button type="button" onclick={() => (creating = false)} class="rounded-lg border border-slate-800 px-2.5 py-1 font-mono text-[11px] text-slate-500 hover:text-slate-300">cancel</button>
        <button type="submit" disabled={saving} class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 disabled:opacity-50">
          {saving ? "saving…" : "create window"}
        </button>
      </div>
    </form>
  {/if}

  {#if loading}
    <p class="font-mono text-[11px] text-slate-500">loading windows…</p>
  {:else if windows.length === 0}
    <div class="rounded-xl border border-dashed border-slate-700 bg-slate-900/30 p-8 text-center text-sm text-slate-500">
      No maintenance windows. Notifications go out whenever a rule fires.
    </div>
  {:else}
    <div class="space-y-2">
      {#each windows as w (w.id)}
        {@const st = windowState(w)}
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <h3 class="truncate font-mono text-sm text-slate-100">{w.name}</h3>
              <span class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {st === 'active' ? 'border-emerald-500/40 text-emerald-300' : st === 'scheduled' ? 'border-sky-500/40 text-sky-300' : 'border-slate-700 text-slate-500'}">
                {st}
              </span>
            </div>
            <p class="mt-1 font-mono text-[11px] text-slate-500">
              {scopeLabel(w)} · {clock(w.starts_at)} → {clock(w.ends_at)}
            </p>
          </div>
          <button type="button" disabled={deleting === w.id} onclick={() => remove(w)} class="font-mono text-[11px] text-slate-600 hover:text-rose-300 disabled:opacity-50">delete</button>
        </div>
      {/each}
    </div>
  {/if}
</section>
