<script>
  let {
    title = "Agent token",
    token = "",
    config = "",
    note = "This token is shown once. Store it in the agent's config before closing.",
    onClose = () => {},
  } = $props();

  let copied = $state("");

  async function copy(text, which) {
    try {
      await navigator.clipboard.writeText(text);
      copied = which;
      setTimeout(() => (copied = ""), 1800);
    } catch {
      copied = "";
    }
  }
</script>

<div
  class="fixed inset-0 z-40 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
  role="dialog"
  aria-modal="true"
  aria-label={title}
>
  <div class="w-full max-w-xl rounded-2xl border border-slate-700 bg-[#0b1219] p-5 shadow-2xl">
    <div class="flex items-start justify-between gap-4">
      <div>
        <h2 class="text-lg font-semibold text-slate-100">{title}</h2>
        <p class="mt-1 text-xs text-slate-500">{note}</p>
      </div>
      <button
        type="button"
        onclick={onClose}
        class="rounded-lg border border-slate-700 px-2 py-1 font-mono text-xs text-slate-400 hover:text-slate-200"
      >
        close
      </button>
    </div>

    <div class="mt-4">
      <div class="flex items-center justify-between">
        <span class="text-[11px] uppercase tracking-wider text-slate-500">token</span>
        <button
          type="button"
          onclick={() => copy(token, "token")}
          class="font-mono text-[11px] text-emerald-400 hover:text-emerald-300"
        >
          {copied === "token" ? "copied" : "copy"}
        </button>
      </div>
      <pre class="mt-1.5 overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-3 py-2.5 font-mono text-xs text-emerald-300">{token}</pre>
    </div>

    {#if config}
      <div class="mt-4">
        <div class="flex items-center justify-between">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">agent config</span>
          <button
            type="button"
            onclick={() => copy(config, "config")}
            class="font-mono text-[11px] text-emerald-400 hover:text-emerald-300"
          >
            {copied === "config" ? "copied" : "copy"}
          </button>
        </div>
        <pre class="mt-1.5 overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-3 py-2.5 font-mono text-xs text-slate-300">{config}</pre>
      </div>
    {/if}

    <div class="mt-5 flex justify-end">
      <button
        type="button"
        onclick={onClose}
        class="rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20"
      >
        done
      </button>
    </div>
  </div>
</div>
