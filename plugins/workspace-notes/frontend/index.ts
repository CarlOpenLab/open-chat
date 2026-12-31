import { defineComponent, h } from "vue";
import type { FrontendPlugin } from "../../../web/src/plugin/types";
import NotesPanel from "./NotesPanel.vue";
import NoteSavedCard from "./NoteSavedCard.vue";
import QuickNoteButton from "./QuickNoteButton.vue";

const NotesWorkspacePane = defineComponent({
  name: "NotesWorkspacePane",
  props: {
    sdk: { type: Object, required: true },
    cwd: { type: String, default: "" },
    conversationId: { type: String, default: null },
  },
  setup(props) {
    return () =>
      h(NotesPanel, {
        sdk: props.sdk as never,
        cwd: props.cwd,
        conversationId: props.conversationId,
        compact: true,
      });
  },
});

export const workspaceNotesPlugin: FrontendPlugin = {
  id: "workspace-notes",
  setup(sdk, api) {
    api.registerNavView({
      id: "notes",
      title: "工作区便签",
      icon: "lucide:sticky-note",
      order: 10,
      component: NotesPanel,
    });

    api.registerWorkspaceTab({
      id: "panel",
      title: "便签",
      icon: "lucide:sticky-note",
      component: NotesWorkspacePane,
    });

    api.registerComposerToolbar({
      id: "quick-note",
      order: 10,
      component: QuickNoteButton,
    });

    api.registerCardRenderer({
      cardType: "note_saved",
      component: NoteSavedCard,
    });

    api.registerSlashCommand({
      name: "note",
      description: "保存一条便签到当前工作区并在对话中生成卡片",
      placeholder: "/note 记录待办或上下文要点",
      async execute(ctx) {
        const text = ctx.args.trim();
        if (!text) {
          sdk.openWorkspaceTab("panel");
          return { handled: true, clearInput: true };
        }
        await sdk.call("add", {
          cwd: ctx.cwd,
          text,
          pinned: false,
          conversationId: ctx.conversationId ?? "",
          emitCard: Boolean(ctx.conversationId),
        });
        sdk.notify("success", "已保存到工作区便签");
        return { handled: true, clearInput: true };
      },
    });
  },
};
