use std::io;
use std::os::unix::process::CommandExt;
use std::process::Command;

pub struct SupervisorGuard;

pub fn configure_command(cmd: &mut Command) {
    let parent_pid = unsafe { libc::getpid() };

    // Garante SIGTERM imediato do kernel se o processo Tauri morrer (inclusive SIGKILL).
    unsafe {
        cmd.pre_exec(move || {
            if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                return Err(io::Error::last_os_error());
            }
            // Fecha janela de corrida caso o pai tenha morrido entre fork() e prctl().
            if libc::getppid() != parent_pid {
                libc::raise(libc::SIGTERM);
            }
            Ok(())
        });
    }
}

pub fn attach_child(_child: &std::process::Child) -> io::Result<SupervisorGuard> {
    Ok(SupervisorGuard)
}
