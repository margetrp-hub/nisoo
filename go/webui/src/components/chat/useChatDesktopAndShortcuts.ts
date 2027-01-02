import { useEffect, type Dispatch, type MutableRefObject, type SetStateAction } from 'react';
import {
  getDesktopInfo,
  subscribeDesktopCareNudge,
  subscribeDesktopPetMode,
  subscribeDesktopQuickFocus,
  subscribeDesktopQuickScreenshot,
} from '../../lib/desktopBridge';
import type { ChatMessage } from './types';
import type { SettingsSectionId } from '../NisooSettingsModal';

export function useChatGlobalShortcuts({
  switchWorkspaceTab,
  setCommandOpen,
  setMobileSheetOpen,
  setInspectorOpen,
  setSidebarOpen,
  setDesktopSidebarExpanded,
  setSettingsTab,
  setPrefsOpen,
  setShortcutsOpen,
  setWorkspaceTab,
  setSearchOpen,
  setMsgQuery,
  searchInputRef,
  composerInputRef,
  clearComposerQuote,
}: {
  switchWorkspaceTab: (tab: 'chat') => void;
  setCommandOpen: Dispatch<SetStateAction<boolean>>;
  setMobileSheetOpen: Dispatch<SetStateAction<boolean>>;
  setInspectorOpen: Dispatch<SetStateAction<boolean>>;
  setSidebarOpen: Dispatch<SetStateAction<boolean>>;
  setDesktopSidebarExpanded: Dispatch<SetStateAction<boolean>>;
  setSettingsTab: Dispatch<SetStateAction<SettingsSectionId>>;
  setPrefsOpen: Dispatch<SetStateAction<boolean>>;
  setShortcutsOpen: Dispatch<SetStateAction<boolean>>;
  setWorkspaceTab: (tab: 'chat') => void;
  setSearchOpen: Dispatch<SetStateAction<boolean>>;
  setMsgQuery: Dispatch<SetStateAction<string>>;
  searchInputRef: MutableRefObject<HTMLInputElement | null>;
  composerInputRef: MutableRefObject<HTMLTextAreaElement | null>;
  clearComposerQuote: () => void;
}) {
  useEffect(() => {
    const onShortcut = (ev: KeyboardEvent) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'k') {
        ev.preventDefault();
        setCommandOpen((v) => !v);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === 'b') {
        ev.preventDefault();
        if (window.innerWidth < 1100) {
          setMobileSheetOpen((v) => !v);
        } else {
          setInspectorOpen((v) => !v);
        }
      } else if ((ev.ctrlKey || ev.metaKey) && !ev.shiftKey && !ev.altKey && ev.key.toLowerCase() === 'b') {
        ev.preventDefault();
        if (window.innerWidth < 768) {
          setSidebarOpen((v) => !v);
        } else {
          setDesktopSidebarExpanded((v) => !v);
        }
      } else if ((ev.ctrlKey || ev.metaKey) && ev.key === ',') {
        ev.preventDefault();
        setSettingsTab('general');
        setPrefsOpen(true);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.key === '/') {
        ev.preventDefault();
        setShortcutsOpen((v) => !v);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === 'f') {
        ev.preventDefault();
        setWorkspaceTab('chat');
        setSearchOpen(true);
        window.setTimeout(() => {
          searchInputRef.current?.focus();
          searchInputRef.current?.select();
        }, 40);
      } else if (
        (ev.altKey && !ev.ctrlKey && !ev.metaKey && ev.key.toLowerCase() === 'n') ||
        ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === 'n')
      ) {
        ev.preventDefault();
        switchWorkspaceTab('chat');
        window.setTimeout(() => composerInputRef.current?.focus(), 60);
        clearComposerQuote();
        setSearchOpen(false);
        setMsgQuery('');
        window.dispatchEvent(new CustomEvent('nisoo:new-session-shortcut'));
      } else if (!ev.ctrlKey && !ev.metaKey && !ev.altKey && !ev.isComposing && ev.keyCode !== 229 && ev.key === '/') {
        const target = ev.target as HTMLElement | null;
        const isEditable =
          target &&
          (target.tagName === 'INPUT' ||
            target.tagName === 'TEXTAREA' ||
            target.tagName === 'SELECT' ||
            target.isContentEditable);
        const hasOpenModal = Boolean(document.querySelector('dialog[open], [role="dialog"]'));
        if (!isEditable && !hasOpenModal) {
          ev.preventDefault();
          switchWorkspaceTab('chat');
          setSearchOpen(true);
          window.setTimeout(() => {
            searchInputRef.current?.focus();
            searchInputRef.current?.select();
          }, 40);
        }
      }
    };
    window.addEventListener('keydown', onShortcut);
    return () => window.removeEventListener('keydown', onShortcut);
  }, [
    clearComposerQuote,
    composerInputRef,
    searchInputRef,
    setCommandOpen,
    setDesktopSidebarExpanded,
    setInspectorOpen,
    setMobileSheetOpen,
    setMsgQuery,
    setPrefsOpen,
    setSearchOpen,
    setSettingsTab,
    setShortcutsOpen,
    setSidebarOpen,
    setWorkspaceTab,
    switchWorkspaceTab,
  ]);
}

export function useChatDesktopShellBridge({
  setDesktopMode,
  setMiniMode,
  setPetMode,
  setPetDisplayMode,
  setStartInPetMode,
  setForegroundSenseEnabled,
  setAlwaysOnTop,
  setSidebarOpen,
  addComposerImages,
  composerInputRef,
  setPrivateMessages,
}: {
  setDesktopMode: Dispatch<SetStateAction<boolean>>;
  setMiniMode: Dispatch<SetStateAction<boolean>>;
  setPetMode: Dispatch<SetStateAction<boolean>>;
  setPetDisplayMode: Dispatch<SetStateAction<'medallion' | 'head' | 'expanded'>>;
  setStartInPetMode: Dispatch<SetStateAction<boolean>>;
  setForegroundSenseEnabled: Dispatch<SetStateAction<boolean>>;
  setAlwaysOnTop: Dispatch<SetStateAction<boolean>>;
  setSidebarOpen: Dispatch<SetStateAction<boolean>>;
  addComposerImages: (uris: string[]) => void;
  composerInputRef: MutableRefObject<HTMLTextAreaElement | null>;
  setPrivateMessages: Dispatch<SetStateAction<ChatMessage[]>>;
}) {
  useEffect(() => {
    void getDesktopInfo().then((info) => {
      setDesktopMode(info.desktop);
      setMiniMode(info.miniMode);
      if (info.petMode) {
        setPetMode(true);
        if (
          info.petDisplayMode === 'head' ||
          info.petDisplayMode === 'expanded' ||
          info.petDisplayMode === 'medallion'
        ) {
          setPetDisplayMode(info.petDisplayMode);
        }
      }
      setStartInPetMode(Boolean(info.startInPetMode));
      setForegroundSenseEnabled(Boolean(info.foregroundSenseEnabled));
      setAlwaysOnTop(info.alwaysOnTop);
    });
    const offFocus = subscribeDesktopQuickFocus(() => {
      setPetMode(false);
      setMiniMode(true);
      setAlwaysOnTop(true);
      setSidebarOpen(false);
      window.setTimeout(() => composerInputRef.current?.focus(), 60);
    });
    const offScreenshot = subscribeDesktopQuickScreenshot((imgUri) => {
      setPetMode(false);
      setMiniMode(true);
      setAlwaysOnTop(true);
      setSidebarOpen(false);
      addComposerImages([imgUri]);
      window.setTimeout(() => composerInputRef.current?.focus(), 80);
    });
    const offPet = subscribeDesktopPetMode((nextPet, nextDisplay) => {
      setPetMode(nextPet);
      if (nextPet) {
        if (nextDisplay === 'head' || nextDisplay === 'expanded' || nextDisplay === 'medallion') {
          setPetDisplayMode(nextDisplay);
        } else {
          setPetDisplayMode('medallion');
        }
        setMiniMode(false);
        setSidebarOpen(false);
      }
    });
    const offCare = subscribeDesktopCareNudge((nudge) => {
      setPrivateMessages((prev) => [
        ...prev,
        {
          id: `care_${Date.now()}`,
          role: 'assistant',
          text: `**${nudge.title}**\n${nudge.body}`,
          createdAt: Date.now(),
        },
      ]);
    });
    return () => {
      offFocus();
      offScreenshot();
      offPet();
      offCare();
    };
  }, [
    addComposerImages,
    composerInputRef,
    setAlwaysOnTop,
    setDesktopMode,
    setForegroundSenseEnabled,
    setMiniMode,
    setPetDisplayMode,
    setPetMode,
    setPrivateMessages,
    setSidebarOpen,
    setStartInPetMode,
  ]);
}
