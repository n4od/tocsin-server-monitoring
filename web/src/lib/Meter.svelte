<script>
  let { label, value, sub = "", percent = null, tone = "accent" } = $props();

  const tones = {
    accent: "bg-emerald-400",
    warn: "bg-amber-400",
    bad: "bg-rose-400",
  };
  const bar = $derived(tones[tone] ?? tones.accent);
  const width = $derived(
    percent == null ? 0 : Math.max(0, Math.min(100, percent)),
  );
</script>

<div class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-3.5">
  <div class="flex items-baseline justify-between gap-3">
    <span class="text-[11px] uppercase tracking-wider text-slate-500">{label}</span>
    <span class="font-mono text-sm text-slate-200">{value}</span>
  </div>
  {#if percent != null}
    <div class="mt-2.5 h-1.5 overflow-hidden rounded-full bg-slate-800">
      <span
        class="block h-full rounded-full {bar} transition-[width] duration-500"
        style="width: {width}%"
      ></span>
    </div>
  {/if}
  {#if sub}
    <div class="mt-1.5 font-mono text-[10.5px] text-slate-500">{sub}</div>
  {/if}
</div>
