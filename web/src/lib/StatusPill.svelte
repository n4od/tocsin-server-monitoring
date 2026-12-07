<script>
  let { status = "pending", live = false } = $props();

  const styles = {
    online: "border-emerald-500/40 bg-emerald-500/10 text-emerald-300",
    offline: "border-rose-500/40 bg-rose-500/10 text-rose-300",
    disabled: "border-slate-600 bg-slate-800/60 text-slate-400",
    pending: "border-amber-500/40 bg-amber-500/10 text-amber-300",
  };
  const dots = {
    online: "bg-emerald-400",
    offline: "bg-rose-400",
    disabled: "bg-slate-500",
    pending: "bg-amber-400",
  };

  const tone = $derived(styles[status] ?? styles.pending);
  const dot = $derived(dots[status] ?? dots.pending);
</script>

<span
  class="inline-flex items-center gap-2 rounded-full border px-2.5 py-1 font-mono text-[11px] uppercase tracking-wider {tone}"
>
  <span class="h-1.5 w-1.5 rounded-full {dot}" class:live-dot={live && status === "online"}></span>
  {status}
</span>
