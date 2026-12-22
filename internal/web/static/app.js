// Small enhancements; the forms also work without JavaScript.
document.addEventListener("DOMContentLoaded", () => {
  const authors = document.getElementById("authors");
  const addAuthor = document.getElementById("add-author");
  if (authors && addAuthor) {
    addAuthor.addEventListener("click", () => {
      const row = authors.querySelector(".author-row").cloneNode(true);
      row.querySelectorAll("input").forEach((i) => { i.value = ""; i.required = false; });
      authors.appendChild(row);
      row.querySelector("input").focus();
    });
    authors.addEventListener("click", (e) => {
      if (!e.target.classList.contains("remove-author")) return;
      const rows = authors.querySelectorAll(".author-row");
      const row = e.target.closest(".author-row");
      if (rows.length > 1) {
        row.remove();
        authors.querySelector(".author-row input").required = true;
      } else {
        row.querySelectorAll("input").forEach((i) => { i.value = ""; });
      }
    });
  }

  // Check the file size before sending it, so a too-large file fails fast.
  const form = document.getElementById("upload-form");
  if (form) {
    const max = Number(form.dataset.maxBytes);
    const file = document.getElementById("file");
    const fileError = document.getElementById("file-error");
    const tooBig = () => file.files.length > 0 && max > 0 && file.files[0].size > max;
    file.addEventListener("change", () => {
      fileError.hidden = !tooBig();
      fileError.textContent = tooBig() ? "This file is larger than the upload limit." : "";
    });
    form.addEventListener("submit", (e) => {
      if (tooBig()) {
        e.preventDefault();
        fileError.hidden = false;
        fileError.textContent = "This file is larger than the upload limit.";
        return;
      }
      document.getElementById("submit").disabled = true;
      document.getElementById("uploading").hidden = false;
    });
  }

  document.querySelectorAll("form[data-confirm]").forEach((f) => {
    f.addEventListener("submit", (e) => {
      if (!confirm(f.dataset.confirm)) e.preventDefault();
    });
  });

  // Prevent double-clicking Publish.
  document.querySelectorAll("form.publish-box").forEach((f) => {
    f.addEventListener("submit", () => {
      f.querySelector("button[type=submit]").disabled = true;
    });
  });
});
