<script>
  import { onMount } from "svelte";
  import { api } from "./api.js";

  let channels = $state([]);
  let loading = $state(false);
  let error = $state("");
  let notice = $state("");
  let editing = $state(null);
  let saving = $state(false);
  let testing = $state("");
  let deleting = $state("");

  const blank = () => ({
    id: "",
    name: "",
    kind: "telegram",
    enabled: true,
    token: "",
    chat_id: "",
    url: "",
    secret: "",
    template: "",
    tokenSet: false,
    secretSet: false,
  });

  const kindHint = {
    telegram: "Bot token and chat id from @BotFather.",
    discord: "Discord channel webhook URL.",
    webhook: "Any HTTP endpoint; JSON payload with the incident.",
  };

  async function load() {
    loading = true;
    error = "";
    try {
      const data = await api.channels();
      channels = data.channels ?? [];
    } catch (err) {
      error = err.message || "could not load channels";
    } finally {
      loading = false;
    }
  }

  function startNew() {
    editing = blank();
  }

  function startEdit(ch) {
    editing = {
      ...blank(),
      id: ch.id,
      name: ch.name,
      kind: ch.kind,
      enabled: ch.enabled,
      token: ch.config?.token ?? "",
      chat_id: ch.config?.chat_id ?? "",
      url: ch.config?.url ?? "",
      secret: ch.config?.secret ?? "",
      template: ch.config?.template ?? "",
      tokenSet: Boolean(ch.config?.token),
      secretSet: Boolean(ch.config?.secret),
    };
  }

  async function save(event) {
    event.preventDefault();
    saving = true;
    error = "";
    notice = "";
    const config = {};
    if (editing.kind === "telegram") {
      if (editing.token) config.token = editing.token;
      config.chat_id = editing.chat_id;
    } else {
      config.url = editing.url;
      if (editing.secret) config.secret = editing.secret;
    }
    if (editing.template) config.template = editing.template;

    const body = {
      name: editing.name,
      kind: editing.kind,
      enabled: Boolean(editing.enabled),
      config,
    };
    try {
      if (editing.id) await api.updateChannel(editing.id, body);
      else await api.createChannel(body);
      editing = null;
      await load();
    } catch (err) {
      error = err.message || "could not save channel";
    } finally {
      saving = false;
    }
  }

  async function test(ch) {
    testing = ch.id;
    error = "";
    notice = "";
    try {
      await api.testChannel(ch.id);
      notice = `test message sent to ${ch.name}`;
    } catch (err) {
      error = err.message || "test delivery failed";
    } finally {
      testing = "";
    }
  }

  async function remove(ch) {
    deleting = ch.id;
    error = "";
    try {
      await api.deleteChannel(ch.id);
      await load();
    } catch (err) {
      error = err.message || "could not delete channel";
    } finally {
      deleting = "";
    }
  }

  onMount(load);
</script>

<section class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-sm font-semibold tracking-wide text-slate-200">Notification channels</h2>
    <button
      type="button"
      onclick={startNew}
      class="rounded-lg bg-emerald-500/15 px-2.5 py-1 font-mono text-[11px] text-emerald-300 ring-1 ring-inset ring-emerald-500/30 transition hover:bg-emerald-500/20"
    >
      + new channel
    </button>
  </div>

  {#if error}
    <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">{error}</div>
  {/if}
  {#if notice}
    <div class="rounded-lg border border-emerald-500/40 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-300">{notice}</div>
  {/if}

  {#if editing}
    <form onsubmit={save} class="rounded-xl border border-slate-800/80 bg-slate-900/50 p-4">
      <h3 class="mb-3 font-mono text-[11px] uppercase tracking-wider text-slate-500">
        {editing.id ? "edit channel" : "new channel"}
      </h3>
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Name</span>
          <input bind:value={editing.name} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
        </label>
        <label class="block">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Kind</span>
          <select bind:value={editing.kind} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200">
            <option value="telegram">telegram</option>
            <option value="discord">discord</option>
            <option value="webhook">webhook</option>
          </select>
        </label>
        {#if editing.kind === "telegram"}
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Bot token</span>
            <input bind:value={editing.token} type="password" placeholder={editing.tokenSet ? "••• keep stored value" : ""} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
          </label>
          <label class="block">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Chat id</span>
            <input bind:value={editing.chat_id} placeholder="-1001234567890" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
          </label>
        {:else}
          <label class="block sm:col-span-2">
            <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Webhook URL</span>
            <input bind:value={editing.url} placeholder="https://…" class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
          </label>
          {#if editing.kind === "webhook"}
            <label class="block sm:col-span-2">
              <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Shared secret (optional header)</span>
              <input bind:value={editing.secret} type="password" placeholder={editing.secretSet ? "••• keep stored value" : ""} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200" />
            </label>
          {/if}
        {/if}
        <label class="block sm:col-span-2">
          <span class="mb-1 block text-[11px] uppercase tracking-wider text-slate-500">Template (optional)</span>
          <textarea bind:value={editing.template} rows="3" placeholder={"{{.Emoji}} [{{.Severity}}] {{.Title}}\n{{.Summary}}"} class="w-full rounded-lg border border-slate-700 bg-slate-950/60 px-2.5 py-1.5 font-mono text-xs text-slate-200"></textarea>
        </label>
      </div>
      <p class="mt-2 font-mono text-[10.5px] text-slate-600">{kindHint[editing.kind]}</p>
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
    <p class="font-mono text-[11px] text-slate-500">loading channels…</p>
  {:else if channels.length === 0}
    <div class="rounded-xl border border-dashed border-slate-700 bg-slate-900/30 p-8 text-center text-sm text-slate-500">
      No delivery channels yet. Incidents still appear in this dashboard.
    </div>
  {:else}
    <div class="grid gap-3 md:grid-cols-2">
      {#each channels as ch (ch.id)}
        <div class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <h3 class="truncate font-mono text-sm text-slate-100">{ch.name}</h3>
                <span class="rounded border border-slate-700 px-1.5 py-0.5 font-mono text-[9px] uppercase tracking-wider text-slate-500">{ch.kind}</span>
              </div>
              <p class="mt-1 truncate font-mono text-[11px] text-slate-500">
                {ch.kind === "telegram" ? `chat ${ch.config?.chat_id ?? "—"}` : (ch.config?.url ?? "—")}
              </p>
            </div>
            <span class="shrink-0 rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {ch.enabled ? 'border-emerald-500/40 text-emerald-300' : 'border-slate-700 text-slate-500'}">
              {ch.enabled ? "enabled" : "disabled"}
            </span>
          </div>
          <div class="mt-3 flex items-center gap-3 border-t border-slate-800/70 pt-3">
            <button type="button" disabled={testing === ch.id} onclick={() => test(ch)} class="font-mono text-[11px] text-emerald-300/80 hover:text-emerald-300 disabled:opacity-50">
              {testing === ch.id ? "sending…" : "send test"}
            </button>
            <button type="button" onclick={() => startEdit(ch)} class="font-mono text-[11px] text-slate-500 hover:text-slate-300">edit</button>
            <button type="button" disabled={deleting === ch.id} onclick={() => remove(ch)} class="ml-auto font-mono text-[11px] text-slate-600 hover:text-rose-300 disabled:opacity-50">delete</button>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>
