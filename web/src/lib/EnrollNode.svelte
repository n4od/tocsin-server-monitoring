<script>
  import { api } from "./api.js";
  import TokenReveal from "./TokenReveal.svelte";

  let { onClose = () => {}, onCreated = () => {} } = $props();

  let name = $state("");
  let labels = $state("");
  let error = $state("");
  let busy = $state(false);
  let result = $state(null);

  function parseLabels(text) {
    const out = {};
    for (const raw of text.split("\n")) {
      const line = raw.trim();
      if (!line) continue;
      const at = line.indexOf("=");
      if (at <= 0) {
        throw new Error(`label ${JSON.stringify(line)} must be key=value`);
      }
      out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
    }
    return out;
  }

  async function submit(event) {
    event.preventDefault();
    error = "";
    busy = true;
    try {
      result = await api.createNode({
        name: name.trim(),
        labels: parseLabels(labels),
      });
      onCreated(result.node);
    } catch (err) {
      error = err.message || "could not enrol node";
    } finally {
      busy = false;
    }
  }
</script>

{#if result}
  <TokenReveal
    title={`Node enrolled: ${result.node.name}`}
    token={result.token}
    config={result.config}
    note="This is the only time the agent token is shown. Copy the config to the server before closing."
    onClose={onClose}
  />
{:else}
  <div
    class="fixed inset-0 z-40 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
    role="dialog"
    aria-modal="true"
    aria-label="Enrol node"
  >
    <div class="w-full max-w-lg rounded-2xl border border-slate-700 bg-[#0b1219] p-5 shadow-2xl">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="text-lg font-semibold text-slate-100">Enrol a node</h2>
          <p class="mt-1 text-xs text-slate-500">
            Creates an agent token. The token is displayed once.
          </p>
        </div>
        <button
          type="button"
          onclick={onClose}
          class="rounded-lg border border-slate-700 px-2 py-1 font-mono text-xs text-slate-400 hover:text-slate-200"
        >
          close
        </button>
      </div>

      <form class="mt-4 space-y-4" onsubmit={submit}>
        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">name</span>
          <input
            bind:value={name}
            type="text"
            required
            placeholder="web-1"
            autocapitalize="none"
            spellcheck="false"
            class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-sm text-slate-200 outline-none focus:border-emerald-500/50"
          />
        </label>

        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">labels (optional)</span>
          <textarea
            bind:value={labels}
            rows="3"
            placeholder="role=web&#10;region=eu-west"
            spellcheck="false"
            class="mt-1 w-full resize-y rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-sm text-slate-200 outline-none focus:border-emerald-500/50"
          ></textarea>
          <span class="mt-1 block text-[11px] text-slate-500">One key=value per line.</span>
        </label>

        {#if error}
          <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">
            {error}
          </div>
        {/if}

        <div class="flex justify-end gap-2">
          <button
            type="button"
            onclick={onClose}
            class="rounded-lg border border-slate-700 px-3 py-1.5 text-sm text-slate-400 hover:text-slate-200"
          >
            cancel
          </button>
          <button
            type="submit"
            disabled={busy}
            class="rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20 disabled:opacity-50"
          >
            {busy ? "enrolling…" : "create node"}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}
