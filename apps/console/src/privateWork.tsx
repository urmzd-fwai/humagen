import { createContext, useContext } from "react";

/**
 * A side thread is the owner's private inference context. Opening one never
 * grants its agent access to a computer in the room it came from.
 */
export const PrivateWork = createContext<{ open?: () => void; side: boolean }>({ side: false });

export function usePrivateWork() {
  return useContext(PrivateWork);
}
