(() => {
  const timeline = document.querySelector("#timeline");
  const messages = document.querySelector("#messages");
  const suggestions = document.querySelector("#suggestions");
  const composer = document.querySelector("#composer");
  const question = document.querySelector("#question");
  const previous = composer.elements.previous;
  const status = document.querySelector("#chat-status");
  const retry = document.querySelector("#retry");
  const storageKey = "go-seek-help:last-turn";
  let busy = false;
  let leaving = false;
  let retryText = "";

  function savedTurn(value) {
    try {
      if (value === undefined) return sessionStorage.getItem(storageKey);
      if (value) sessionStorage.setItem(storageKey, value);
      else sessionStorage.removeItem(storageKey);
    } catch {
      // The chat also works when session storage is disabled.
    }
  }

  function scrollToLatest() {
    timeline.scrollTop = timeline.scrollHeight;
  }

  const viewport = window.visualViewport;
  const messenger = document.querySelector(".messenger");
  function resizeChat() {
    const nearBottom = timeline.scrollHeight - timeline.scrollTop - timeline.clientHeight < 32;
    if (viewport?.scale === 1 && document.activeElement === question) {
      messenger.style.setProperty("--chat-height", viewport.height + "px");
    } else {
      messenger.style.removeProperty("--chat-height");
    }
    if (nearBottom) requestAnimationFrame(scrollToLatest);
  }
  viewport?.addEventListener("resize", resizeChat);
  question.addEventListener("focus", resizeChat);
  question.addEventListener("blur", resizeChat);

  function sizeInput() {
    question.style.height = "auto";
    question.style.height = question.scrollHeight + 2 + "px";
  }

  function setStatus(text, error = false) {
    status.textContent = text;
    status.classList.toggle("error", error);
  }

  function setBusy(value) {
    busy = value;
    for (const button of document.querySelectorAll(".send, #suggestions button")) {
      button.disabled = value;
    }
  }

  async function loadConversation(url, options) {
    const response = await fetch(url, options);
    if (!response.ok) {
      const contentType = response.headers.get("content-type") || "";
      const text = contentType.startsWith("text/plain") ? (await response.text()).trim() : "";
      throw new Error(text || "Couldn’t load the conversation. Try again.");
    }
    const page = new DOMParser().parseFromString(await response.text(), "text/html");
    const updatedMessages = page.querySelector("#messages");
    const updatedSuggestions = page.querySelector("#suggestions");
    const turn = page.querySelector("#composer input[name=previous]")?.value;
    if (!updatedMessages || !updatedSuggestions || !turn) {
      throw new Error("Couldn’t load the conversation. Try again.");
    }
    if (leaving) return;
    // Preserve open sources on turns that are still in the conversation.
    const existing = Array.from(messages.querySelectorAll("[data-turn]"));
    const knownTurns = new Set(existing.map(item => item.dataset.turn));
    for (const item of updatedMessages.children) {
      if (!knownTurns.has(item.dataset.turn)) existing.push(item);
    }
    for (const item of existing) item.removeAttribute("id");
    existing[existing.length - 1].id = "latest";
    messages.replaceChildren(...existing.slice(-40));
    suggestions.replaceChildren(...updatedSuggestions.children);
    previous.value = turn;
    savedTurn(turn);
  }

  async function send(text, clearComposer) {
    if (busy || !text) return;
    retry.hidden = true;
    retryText = "";

    const pending = document.querySelector("#pending-turn").content.firstElementChild.cloneNode(true);
    pending.querySelector(".outgoing .bubble").textContent = text;
    messages.querySelector(".welcome")?.setAttribute("hidden", "");
    messages.append(pending);
    if (clearComposer) {
      question.value = "";
      sizeInput();
    }
    setBusy(true);
    setStatus("Go Seek Help is working on your answer…");
    scrollToLatest();

    try {
      await loadConversation("/ask", {
        method: "POST",
        body: new URLSearchParams({ question: text, previous: previous.value }),
      });
      setStatus("Reply received.");
      scrollToLatest();
    } catch (error) {
      retryText = text;
      retry.hidden = false;
      setStatus(error instanceof TypeError ? "Connection lost. Your message couldn’t be sent." : error.message, true);
    } finally {
      pending.remove();
      messages.querySelector(".welcome")?.removeAttribute("hidden");
      setBusy(false);
    }
  }

  composer.addEventListener("submit", event => {
    event.preventDefault();
    const text = question.value.trim();
    if (text) send(text, true);
    if (matchMedia("(pointer: fine)").matches) question.focus();
  });
  suggestions.addEventListener("submit", event => {
    event.preventDefault();
    send(event.submitter?.value || "", false);
  });
  retry.addEventListener("click", () => send(retryText, false));
  question.addEventListener("input", sizeInput);
  question.addEventListener("keydown", event => {
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing && event.keyCode !== 229) {
      event.preventDefault();
      if (!busy) composer.requestSubmit();
    }
  });
  document.querySelector("#new-chat").addEventListener("click", event => {
    if (!event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      leaving = true;
      savedTurn("");
    }
  });

  window.addEventListener("pageshow", () => { leaving = false; });

  if (previous.value) {
    savedTurn(previous.value);
    scrollToLatest();
  } else {
    const turn = savedTurn();
    if (turn) {
      setBusy(true);
      loadConversation("/conversation", { headers: { "X-Conversation-Turn": turn } })
        .then(scrollToLatest)
        .catch(() => setStatus("Couldn’t restore your last conversation. You can start a new one."))
        .finally(() => setBusy(false));
    }
  }
})();
