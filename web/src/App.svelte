<script>
  import { onMount } from "svelte";
  import Fleet from "./lib/Fleet.svelte";
  import NodeDetail from "./lib/NodeDetail.svelte";
  import Login from "./lib/Login.svelte";
  import Setup from "./lib/Setup.svelte";
  import Account from "./lib/Account.svelte";
  import Alerts from "./lib/Alerts.svelte";
  import { api, setCSRF, onUnauthorized } from "./lib/api.js";

  function parseHash() {
    const raw = window.location.hash.replace(/^#\/?/, "");
    if (raw.startsWith("n/")) {
      return { view: "node", name: decodeURIComponent(raw.slice(2)) };
    }
    if (raw === "account") {
      return { view: "account" };
    }
    if (raw === "alerts") {
      return { view: "alerts" };
    }
    return { view: "fleet" };
  }

  let route = $state(parseHash());
  let auth = $state({
    loading: true,
    authenticated: false,
    setup_required: false,
    user: null,
  });
  let nodes = $state([]);
  let meta = $state(null);
  let alertCounts = $state({ open_incidents: 0, acknowledged_incidents: 0, enabled_rules: 0 });
  let connected = $state(false);
  let healthy = $state(false);
  let source = null;

  const current = $derived(
    route.view === "node"
      ? (nodes.find(
          (n) => n.name === route.name || n.id === route.name,
        ) ?? null)
      : null,
  );

  function applyAuth(data) {
    setCSRF(data.csrf_token);
    auth = {
      loading: false,
      authenticated: Boolean(data.authenticated),
      setup_required: Boolean(data.setup_required),
      user: data.user ?? null,
    };
  }

  async function loadData() {
    try {
      const [list, info, summary] = await Promise.all([
        api.nodes(),
        api.meta(),
        api.alertSummary(),
      ]);
      nodes = list.nodes ?? [];
      meta = info;
      alertCounts = summary;
    } catch {
      /* auth handler or the next SSE frame will recover */
    }
  }

  function stopEvents() {
    if (source) {
      source.close();
      source = null;
    }
    connected = false;
  }

  function startEvents() {
    if (source) return;
    const es = new EventSource("/api/v1/events");
    source = es;
    es.onopen = () => (connected = true);
    es.onerror = () => (connected = false);
    es.addEventListener("nodes", (event) => {
      try {
        const payload = JSON.parse(event.data);
        nodes = payload.nodes ?? [];
        connected = true;
      } catch {
        /* ignore malformed frame */
      }
    });
  }

  async function refreshStatus() {
    try {
      const data = await api.status();
      applyAuth(data);
      if (data.authenticated) {
        await loadData();
        startEvents();
      } else {
        nodes = [];
        stopEvents();
      }
    } catch {
      auth = { ...auth, loading: false };
    }
  }

  async function handleAuthenticated(data) {
    applyAuth({ ...data, authenticated: true, setup_required: false });
    startEvents();
    await loadData();
    if (route.view === "node" || route.view === "account" || route.view === "alerts") {
      window.location.hash = "#/";
    }
  }

  async function logout() {
    try {
      await api.logout();
    } catch {
      /* the session may already be gone */
    }
    stopEvents();
    setCSRF("");
    nodes = [];
    auth = {
      loading: false,
      authenticated: false,
      setup_required: false,
      user: null,
    };
    window.location.hash = "#/";
  }

  onMount(() => {
    onUnauthorized(() => {
      stopEvents();
      setCSRF("");
      nodes = [];
      auth = {
        loading: false,
        authenticated: false,
        setup_required: false,
        user: null,
      };
    });

    const onHash = () => {
      route = parseHash();
      window.scrollTo({ top: 0, behavior: "instant" });
    };
    window.addEventListener("hashchange", onHash);

    refreshStatus();

    const checkHealth = () =>
      api.health().then(() => (healthy = true)).catch(() => (healthy = false));
    const refreshCounts = () => {
      if (!auth.authenticated) return;
      api
        .alertSummary()
        .then((summary) => (alertCounts = summary))
        .catch(() => {});
    };
    checkHealth();
    const healthTimer = setInterval(() => {
      checkHealth();
      refreshCounts();
    }, 20000);

    return () => {
      window.removeEventListener("hashchange", onHash);
      clearInterval(healthTimer);
      stopEvents();
    };
  });
</script>

{#if auth.loading}
  <div class="flex min-h-screen items-center justify-center font-mono text-sm text-slate-500">
    loading…
  </div>
{:else if auth.setup_required}
  <Setup onDone={handleAuthenticated} />
{:else if !auth.authenticated}
  <Login onDone={handleAuthenticated} />
{:else}
  <div class="flex min-h-screen flex-col">
    <header class="sticky top-0 z-20 border-b border-slate-800/80 bg-[#070b10]/85 backdrop-blur-md">
      <div class="mx-auto flex w-full max-w-[1200px] flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-6">
        <div class="flex items-center gap-4">
          <a href="#/" class="group flex items-center gap-2.5">
            <span class="relative inline-flex h-4 w-4 items-center justify-center">
              <span class="absolute inset-0 rounded-full border-2 border-emerald-400 shadow-[0_0_16px_rgba(77,216,176,0.35)]"></span>
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
            </span>
            <span class="font-mono text-[15px] font-semibold tracking-wide text-slate-100">tocsin</span>
            <span class="rounded-full border border-emerald-500/30 px-1.5 py-0.5 font-mono text-[9px] uppercase tracking-[0.14em] text-emerald-400">
              M4
            </span>
          </a>

          <nav class="flex items-center gap-1">
            <a
              href="#/"
              class="rounded-md px-2 py-1 font-mono text-[11px] transition {route.view === 'fleet'
                ? 'bg-slate-800/70 text-slate-200'
                : 'text-slate-500 hover:text-slate-300'}"
            >
              fleet
            </a>
            <a
              href="#/alerts"
              class="inline-flex items-center gap-1.5 rounded-md px-2 py-1 font-mono text-[11px] transition {route.view === 'alerts'
                ? 'bg-slate-800/70 text-slate-200'
                : 'text-slate-500 hover:text-slate-300'}"
            >
              alerts
              {#if alertCounts.open_incidents + alertCounts.acknowledged_incidents > 0}
                <span class="rounded-full bg-rose-500/20 px-1.5 py-0.5 font-mono text-[9px] text-rose-300">
                  {alertCounts.open_incidents + alertCounts.acknowledged_incidents}
                </span>
              {/if}
            </a>
            <a
              href="#/account"
              class="rounded-md px-2 py-1 font-mono text-[11px] transition {route.view === 'account'
                ? 'bg-slate-800/70 text-slate-200'
                : 'text-slate-500 hover:text-slate-300'}"
            >
              account
            </a>
          </nav>
        </div>

        <div class="flex items-center gap-3">
          {#if meta}
            <span class="hidden font-mono text-[11px] text-slate-500 sm:inline">
              {meta.mode} · v{meta.version}
            </span>
          {/if}
          <span class="hidden font-mono text-[11px] text-slate-400 md:inline">
            {auth.user?.username}
          </span>
          <span
            class="inline-flex items-center gap-2 rounded-full border px-2.5 py-1 font-mono text-[11px] {healthy
              ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-300'
              : 'border-rose-500/40 bg-rose-500/10 text-rose-300'}"
          >
            <span
              class="h-1.5 w-1.5 rounded-full {healthy ? 'bg-emerald-400' : 'bg-rose-400'}"
              class:live-dot={healthy}
            ></span>
            {healthy ? "healthy" : "degraded"}
          </span>
          <button
            type="button"
            onclick={logout}
            class="rounded-lg border border-slate-800 px-2.5 py-1 font-mono text-[11px] text-slate-500 transition hover:border-rose-500/40 hover:text-rose-300"
          >
            sign out
          </button>
        </div>
      </div>
    </header>

    <main class="mx-auto w-full max-w-[1200px] flex-1 px-4 py-7 sm:px-6 sm:py-9">
      {#if route.view === "node"}
        <NodeDetail
          name={route.name}
          fleetNode={current}
          onRemoved={() => {
            window.location.hash = "#/";
            loadData();
          }}
        />
      {:else if route.view === "account"}
        <Account
          user={auth.user}
          onLogout={logout}
          onUserChanged={(user) => (auth = { ...auth, user })}
        />
      {:else if route.view === "alerts"}
        <Alerts
          {nodes}
          onCountsChanged={(counts) => (alertCounts = counts)}
        />
      {:else}
        <section class="mb-7">
          <h1 class="text-2xl font-semibold tracking-tight text-slate-100 sm:text-3xl">
            Your fleet, at a glance.
          </h1>
          <p class="mt-2 max-w-2xl text-sm text-slate-400">
            Live CPU, memory, load and I/O across every server. Pick a node for
            history up to a month and the context behind a spike.
          </p>
        </section>
        <Fleet {nodes} {connected} onRefresh={loadData} />
      {/if}
    </main>

    <footer class="border-t border-slate-800/70">
      <div class="mx-auto flex w-full max-w-[1200px] flex-wrap items-center justify-between gap-2 px-4 py-5 font-mono text-[11px] text-slate-600 sm:px-6">
        <span>tocsin · MIT licensed</span>
        <span>hub · agent · all-in-one</span>
      </div>
    </footer>
  </div>
{/if}
