// Hands a file to the visitor in the way their device can actually keep it.
const $ = id => document.getElementById(id);

// Safari on iPhone and iPad often ignores or loses downloads made by a page,
// and other iOS browsers and in-app views share its engine. The share sheet
// works, and is the only way to reach Photos. An iPad calls itself a Mac.
export const ios = /iP(hone|ad|od)/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);

function link(file) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(file); a.download = file.name; a.hidden = true;
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 120000);
}

const shareable = file => { try { return !!navigator.canShare?.({ files: [file] }); } catch { return false; } };
// Resolves to false when the sheet could not open. Closing it is a choice, not a failure.
const share = file => navigator.share({ files: [file] }).then(() => true, e => e.name === 'AbortError');

// Offers every way left: a fresh tap for the share sheet, holding the picture, or a plain link.
function sheet(file) {
  const d = $('keep'), url = URL.createObjectURL(file), img = $('keepimg'), can = shareable(file);
  const picture = file.type.startsWith('image/');
  img.hidden = $('keephold').hidden = !picture;
  img.onerror = () => { img.hidden = $('keephold').hidden = true; };
  if (picture) img.src = url; else img.removeAttribute('src');
  $('keepname').textContent = file.name;
  $('keepshare').hidden = !can;
  $('keepshare').onclick = async () => { if (await share(file)) d.close(); };
  $('keeplink').onclick = () => link(file);
  d.onclose = () => setTimeout(() => URL.revokeObjectURL(url), 60000);
  d.showModal();
}

export async function save(blob, name, type) {
  const file = new File([blob], name, { type: type || blob.type || 'application/octet-stream' });
  if (!ios) link(file);
  else if (!shareable(file) || !await share(file)) sheet(file);
}
