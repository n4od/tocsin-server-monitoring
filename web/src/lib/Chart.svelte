<script>
  import { onMount } from "svelte";
  import uPlot from "uplot";
  import "uplot/dist/uPlot.min.css";

  let {
    data = null,
    series = [],
    height = 220,
    yFormat = (v) => v,
    key = "",
  } = $props();

  let el = $state(null);
  let chart = null;
  let renderedSignature = "";

  const axis = {
    stroke: "#8b98a5",
    grid: { stroke: "#1e2936", width: 1 },
    ticks: { stroke: "#1e2936", width: 1 },
    font: "10px ui-monospace, monospace",
  };

  const hasData = $derived(Boolean(data && data[0] && data[0].length > 0));

  function options(width) {
    return {
      width,
      height,
      padding: [10, 10, 0, 10],
      cursor: { drag: { x: true, y: false }, focus: { prox: 24 } },
      legend: { show: true },
      scales: { x: { time: true } },
      axes: [
        { ...axis, values: (u, vals) => vals.map((v) => uPlot.fmtDate("{HH}:{mm}")(new Date(v * 1000))) },
        { ...axis, size: 56, values: (u, vals) => vals.map((v) => yFormat(v)) },
      ],
      series: [
        { label: "time" },
        ...series.map((s) => ({
          label: s.label,
          stroke: s.color,
          width: s.width ?? 1.6,
          fill: s.fill,
          points: { show: false },
          value: (u, v) => (v == null ? "—" : (s.format ?? yFormat)(v)),
        })),
      ],
    };
  }

  onMount(() => {
    const observer = new ResizeObserver(() => {
      if (chart && el) chart.setSize({ width: el.clientWidth, height });
    });
    if (el) observer.observe(el);
    return () => {
      observer.disconnect();
      chart?.destroy();
      chart = null;
    };
  });

  $effect(() => {
    const signature = `${key}|${height}|${series
      .map((s) => `${s.label}:${s.color}`)
      .join("|")}`;
    // Track reactive props used inside options().
    data;
    yFormat;

    if (!el || !data) return;

    if (!chart || signature !== renderedSignature) {
      chart?.destroy();
      chart = new uPlot(options(el.clientWidth || 600), data, el);
      renderedSignature = signature;
      return;
    }
    chart.setData(data);
  });
</script>

<div class="relative w-full">
  <div bind:this={el} class="w-full"></div>
  {#if !hasData}
    <div
      class="pointer-events-none absolute inset-0 flex items-center justify-center font-mono text-xs text-slate-500"
    >
      no samples in this range
    </div>
  {/if}
</div>
