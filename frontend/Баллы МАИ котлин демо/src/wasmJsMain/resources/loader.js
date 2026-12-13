(() => {
  const status = document.getElementById("load-status");
  // A WasmGC module with a single empty struct type.
  const available = typeof WebAssembly !== "undefined" &&
    WebAssembly.validate(Uint8Array.from([0,97,115,109,1,0,0,0,1,3,1,95,0]));
  if (!available) {
    status.textContent = "Обновите браузер до версии с поддержкой WebAssembly GC.";
    return;
  }
  const failure = () => {
    if (status.isConnected) status.textContent = "Приложение не загрузилось. Проверьте соединение и обновите страницу.";
  };
  window.addEventListener("error", failure);
  window.addEventListener("unhandledrejection", failure);
  const script = document.createElement("script");
  script.src = "/mai-points.js";
  script.onerror = failure;
  document.body.appendChild(script);
})();
