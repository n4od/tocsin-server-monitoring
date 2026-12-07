<script>
  import { onMount } from "svelte";
  import { api } from "./api.js";

  let { nodes = [] } = $props();

  let rules = $state([]);
  let metrics = $state([]);
  let operators = $state([]);
  let loading = $state(false);
  let error = $state("");
  let editing = $state(null);
  let saving = $state(false);
  let deleting = $state("");

  const blank = () => ({
    id: "",
    name: "",
    metric: "cpu_pct",
    operator: ">",
    target: "",
    threshold: 90,
    for_seconds: 0,
    severity: "warning",
    scope: "global",
    node_id: "",
    labelsText: "",
    hysteresis: 0,
    cooldown_seconds: 0,
    enabled: true,
    builtin: false,
  });

  const deviceMetrics = new Set([
    "disk_pct",
    "net_rx_bps",
    "net_tx_bps",
    "disk_read_bps",
    "disk_write_bps",
    "disk_read_iops",
    "disk_write_iops",
  ]);

  const isDevice = $derived(deviceMetrics.has(editing?.metric));

  async function load() {
    loading = true;
    error = "";
    try {
      const data = await api.rules();
      rules = data.rules ?? [];
      metrics = data.metrics ?? [];
      operators = data.operators ?? [];
    } catch (err) {
      error = err.message || "could not load rules";
    } finally {
      loading = false;
    }
  }

  function startNew() {
    editing = blank();
  }

  function startEdit(rule) {
    editing = {
      ...blank(),
      ...rule,
      labelsText: Object.entries(rule.labels ?? {})
        .map(([k, v]) => `${k}=${v}`)
        .join(", "),
    };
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
    const body = {
      name: editing.name,
      metric: editing.metric,
      operator: editing.operator,
      target: editing.target,
      threshold: Number(editing.threshold),
      for_seconds: Number(editing.for_seconds),
      severity: editing.severity,
      scope: editing.builtin ? "global" : editing.scope,
      node_id: editing.node_id,
      labels: parseLabels(editing.labelsText),
      hysteresis: Number(editing.hysteresis),
      cooldown_seconds: Number(editing.cooldown_seconds),
      enabled: Boolean(editing.enabled),
    };
    try {
      if (editing.id) await api.updateRule(editing.id, body);
      else await api.createRule(body);
      editing = null;
      await load();
    } catch (err) {
      error = err.message || "could not save rule";
    } finally {
      saving = false;
    }
  }

  async function remove(rule) {
    deleting = rule.id;
    error = "";
    try {
      await api.deleteRule(rule.id);
      await load();
    } catch (err) {
      error = err.message || "could not delete rule";
    } finally {
      deleting = "";
    }
  }

  async function toggle(rule) {
    error = "";
    try {
      await api.updateRule(rule.id, {
        name: rule.name,
        metric: rule.metric,
        operator: rule.operator,
        target: rule.target ?? "",
        threshold: rule.threshold,
        for_seconds: rule.for_seconds,
        severity: rule.severity,
        scope: rule.scope,
        node_id: rule.node_id ?? "",
        labels: rule.labels ?? {},
        hysteresis: rule.hysteresis,
        cooldown_seconds: rule.cooldown_seconds,
        enabled: !rule.enabled,
      });
      await load();
    } catch (err) {
      error = err.message || "could not update rule";
    }
  }

  function scopeLabel(rule) {
    if (rule.scope === "node") return `node ${rule.node_id}`;
    if (rule.scope === "label") {
      return Object.entries(rule.labels ?? {})
        .map(([k, v]) => `${k}=${v}`)
        .join(", ");
    }
    return "fleet-wide";
  }

  onMount(load);
</script>

<section class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-sm font-semibold tracking-wide text-slate-200">Threshold rules</h2>
    <button
      type="button"
      onclick={startNew}
      class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 transition hover:bg-emerald-500/20"
    >
      + new rule
    </button>
  </div>

  {#if error}
    <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">{error}</div>
  {/if}

  {#if editing}
    <form onsubmit={save} class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <h3 class="mb-3 font-mono text-[11px] uppercase tracking-wider text-slate-500">
        {editing.id ? "edit rule" : "new rule"}
      </h3>
      <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Name</span>
          <input bind:value={editing.name} disabled={editing.builtin} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200 disabled:opacity-60" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Metric</span>
          <select bind:value={editing.metric} disabled={editing.builtin} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200 disabled:opacity-60">
            {#each metrics as m (m)}<option value={m}>{m}</option>{/each}
          </select>
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Operator</span>
          <select bind:value={editing.operator} disabled={editing.builtin} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200 disabled:opacity-60">
            {#each operators as op (op)}<option value={op}>{op}</option>{/each}
          </select>
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Threshold</span>
          <input type="number" step="any" bind:value={editing.threshold} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        {#if isDevice}
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Target (mount / iface / device)</span>
            <input bind:value={editing.target} placeholder="any device" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
          </label>
        {/if}
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Severity</span>
          <select bind:value={editing.severity} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
            <option value="info">info</option>
            <option value="warning">warning</option>
            <option value="critical">critical</option>
          </select>
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">For (seconds)</span>
          <input type="number" min="0" bind:value={editing.for_seconds} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Hysteresis</span>
          <input type="number" step="any" min="0" bind:value={editing.hysteresis} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Cooldown (seconds)</span>
          <input type="number" min="0" bind:value={editing.cooldown_seconds} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        {#if !editing.builtin}
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Scope</span>
            <select bind:value={editing.scope} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
              <option value="global">fleet-wide</option>
              <option value="node">single node</option>
              <option value="label">node label</option>
            </select>
          </label>
          {#if editing.scope === "node"}
            <label class="block">
              <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Node</span>
              <select bind:value={editing.node_id} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
                <option value="">select a node</option>
                {#each nodes as n (n.id)}<option value={n.id}>{n.name}</option>{/each}
              </select>
            </label>
          {:else if editing.scope === "label"}
            <label class="block sm:col-span-2">
              <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Labels (key=value, comma separated)</span>
              <input bind:value={editing.labelsText} placeholder="role=web, env=prod" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
            </label>
          {/if}
        {/if}
      </div>
      <div class="mt-4 flex items-center gap-3">
        <label class="flex items-center gap-2 font-mono text-[11px] text-slate-400">
          <input type="checkbox" bind:checked={editing.enabled} class="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950" />
          enabled
        </label>
        <div class="ml-auto flex items-center gap-2">
          <button type="button" onclick={() => (editing = null)} class="rounded-lg border border-slate-800 px-2.5 py-1 font-mono text-[11px] text-slate-500 hover:text-slate-300">cancel</button>
          <button type="submit" disabled={saving} class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 disabled:opacity-50">
            {saving ? "saving…" : "save"}
          </button>
        </div>
      </div>
    </form>
  {/if}

  {#if loading}
    <p class="font-mono text-[11px] text-slate-500">loading rules…</p>
  {:else}
    <div class="overflow-x-auto rounded-xl border border-slate-800/80">
      <table class="w-full min-w-[720px] text-left text-sm">
        <thead class="bg-slate-900/60 font-mono text-[10px] uppercase tracking-wider text-slate-500">
          <tr>
            <th class="px-3 py-2">Rule</th>
            <th class="px-3 py-2">Condition</th>
            <th class="px-3 py-2">Scope</th>
            <th class="px-3 py-2">Severity</th>
            <th class="px-3 py-2">State</th>
            <th class="px-3 py-2"></th>
          </tr>
        </thead>
        <tbody class="divide-y divide-slate-800/70">
          {#each rules as rule (rule.id)}
            <tr class="bg-slate-900/20 hover:bg-slate-900/40">
              <td class="px-3 py-2">
                <div class="flex items-center gap-2">
                  <span class="font-mono text-xs text-slate-200">{rule.name}</span>
                  {#if rule.builtin}
                    <span class="rounded border border-slate-700 px-1 py-0.5 font-mono text-[9px] uppercase tracking-wider text-slate-500">builtin</span>
                  {/if}
                </div>
              </td>
              <td class="px-3 py-2 font-mono text-[11px] text-slate-400">
                {rule.metric} {rule.operator} {rule.threshold}{#if rule.target} · {rule.target}{/if}
                {#if rule.for_seconds > 0}<span class="text-slate-600"> for {rule.for_seconds}s</span>{/if}
              </td>
              <td class="px-3 py-2 font-mono text-[11px] text-slate-500">{scopeLabel(rule)}</td>
              <td class="px-3 py-2">
                <span class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {rule.severity === 'critical' ? 'border-rose-500/40 text-rose-300' : rule.severity === 'warning' ? 'border-amber-500/40 text-amber-300' : 'border-sky-500/40 text-sky-300'}">
                  {rule.severity}
                </span>
              </td>
              <td class="px-3 py-2">
                <button type="button" onclick={() => toggle(rule)} class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {rule.enabled ? 'border-emerald-500/40 text-emerald-300' : 'border-slate-700 text-slate-500'}">
                  {rule.enabled ? "enabled" : "disabled"}
                </button>
              </td>
              <td class="px-3 py-2 text-right">
                <button type="button" onclick={() => startEdit(rule)} class="font-mono text-[11px] text-slate-500 hover:text-slate-300">edit</button>
                {#if !rule.builtin}
                  <button type="button" disabled={deleting === rule.id} onclick={() => remove(rule)} class="ml-3 font-mono text-[11px] text-slate-600 hover:text-rose-300 disabled:opacity-50">delete</button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>
