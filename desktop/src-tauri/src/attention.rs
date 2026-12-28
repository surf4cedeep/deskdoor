//! Taskbar attention for pending approvals.
//!
//! Pure state machine: the window should flash (Windows taskbar) or
//! carry the urgency hint (Linux) exactly while an approval is pending
//! AND the window is not focused. Focusing stops it; minimizing or
//! losing focus again with the approval still undecided restarts it;
//! deciding, expiring or cancelling (pending count back to zero)
//! stops it for good.

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum AttentionAction {
    /// Start flashing / set the urgency hint.
    Start,
    /// Stop flashing / clear the urgency hint.
    Stop,
    /// Nothing changed; leave the window as it is.
    None,
}

#[derive(Clone, Copy, Debug)]
pub struct AttentionState {
    pending: usize,
    focused: bool,
    flashing: bool,
}

impl AttentionState {
    pub fn new(focused: bool) -> Self {
        Self {
            pending: 0,
            focused,
            flashing: false,
        }
    }

    fn desired(&self) -> bool {
        self.pending > 0 && !self.focused
    }

    fn reconcile(&mut self) -> AttentionAction {
        match (self.desired(), self.flashing) {
            (true, false) => {
                self.flashing = true;
                AttentionAction::Start
            }
            (false, true) => {
                self.flashing = false;
                AttentionAction::Stop
            }
            _ => AttentionAction::None,
        }
    }

    /// The frontend reports how many approvals are waiting. Zero means
    /// every approval was decided, expired or cancelled.
    pub fn set_pending(&mut self, pending: usize) -> AttentionAction {
        self.pending = pending;
        self.reconcile()
    }

    /// Focus gained stops the flash; focus lost (including minimize)
    /// restarts it while an approval is still pending.
    pub fn set_focused(&mut self, focused: bool) -> AttentionAction {
        self.focused = focused;
        self.reconcile()
    }
}

#[cfg(test)]
mod tests {
    use super::{AttentionAction, AttentionState};

    #[test]
    fn pending_while_unfocused_starts_flashing() {
        let mut st = AttentionState::new(false);
        assert_eq!(st.set_pending(1), AttentionAction::Start);
        // A second approval while already flashing changes nothing.
        assert_eq!(st.set_pending(2), AttentionAction::None);
    }

    #[test]
    fn pending_while_focused_does_not_flash_until_focus_lost() {
        let mut st = AttentionState::new(true);
        assert_eq!(st.set_pending(1), AttentionAction::None);
        // Minimize / alt-tab away without deciding: start flashing.
        assert_eq!(st.set_focused(false), AttentionAction::Start);
    }

    #[test]
    fn focusing_stops_and_minimizing_undecided_restarts() {
        let mut st = AttentionState::new(false);
        assert_eq!(st.set_pending(1), AttentionAction::Start);
        assert_eq!(st.set_focused(true), AttentionAction::Stop);
        // Still undecided and minimized again: flash again.
        assert_eq!(st.set_focused(false), AttentionAction::Start);
        assert_eq!(st.set_focused(true), AttentionAction::Stop);
    }

    #[test]
    fn deciding_or_expiring_stops_for_good() {
        let mut st = AttentionState::new(false);
        assert_eq!(st.set_pending(1), AttentionAction::Start);
        // Decided / expired / cancelled: queue empty.
        assert_eq!(st.set_pending(0), AttentionAction::Stop);
        // Losing focus afterwards must not restart anything.
        assert_eq!(st.set_focused(true), AttentionAction::None);
        assert_eq!(st.set_focused(false), AttentionAction::None);
    }

    #[test]
    fn queue_draining_partially_keeps_flashing() {
        let mut st = AttentionState::new(false);
        assert_eq!(st.set_pending(3), AttentionAction::Start);
        assert_eq!(st.set_pending(1), AttentionAction::None);
        assert_eq!(st.set_pending(0), AttentionAction::Stop);
    }

    #[test]
    fn focus_changes_without_pending_never_flash() {
        let mut st = AttentionState::new(true);
        assert_eq!(st.set_focused(false), AttentionAction::None);
        assert_eq!(st.set_focused(true), AttentionAction::None);
        assert_eq!(st.set_pending(0), AttentionAction::None);
    }
}
