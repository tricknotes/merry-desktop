// The page is in the URL fragment, so that back and reload work.
import { useEffect, useState } from "preact/hooks";

export const go = (hash: string): void => {
  if (location.hash !== hash) location.hash = hash;
};

/** The parts of "#/project/shop/logs". */
export function useRoute(): string[] {
  const read = () => location.hash.replace(/^#\/?/, "").split("/").map(decodeURIComponent);
  const [route, setRoute] = useState(read);
  useEffect(() => {
    const f = () => setRoute(read());
    addEventListener("hashchange", f);
    return () => removeEventListener("hashchange", f);
  }, []);
  return route;
}
