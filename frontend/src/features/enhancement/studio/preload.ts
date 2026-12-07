/** Loads images completely before they are shown, so a comparison and its description change together. */
export function preload(urls: string[]): Promise<void> {
  return Promise.all(urls.map((url) => new Promise<void>((resolve, reject) => {
    const image = new Image();
    image.onload = () => resolve();
    image.onerror = () => reject(new Error("image unavailable"));
    image.src = url;
  }))).then(() => undefined);
}
