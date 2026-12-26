# An install looks hung, or counts as done on weak proof

- **Rules:** OS-45, OS-89, OS-91, OS-92, OS-93, OS-101, RHEL-78, REDFISH-24
- **Source:** seen on physical servers and in virtual machines with the older code
- **Code on main-v3:** `tasks/apply.yml` of the role `managedos_install_anaconda`

## Weak proofs

- **Power off is no proof.** A machine that lost its power looks like one whose
  installer ended. The next start then runs the old system.
- **Port 22 is no proof.** A foreign system answered on the address, and the tool tried
  60 logins on it. Make the SSH host key of the new system before the install and
  compare it at the first login.
- **A guest agent is no proof.** It answers before `sshd` does.
- **A mark that is written too early.** The mark of a finished install stood in the
  middle of the last script. A failure after it left a mark all the same. Write it as
  the very last act.
- **The proof never ran.** A program read a value in a wrong way, so the proof of the
  login failed at every install. Nobody saw it, because only a later reading had ever
  completed one. Test the proof on the way that a normal install takes.
- **Two ways to read.** The way after a cut looked at fewer facts than the normal one,
  and called an unfinished machine done. Use one function for both.

## Times that were seen

| What | Time |
| --- | --- |
| Install from a DVD in a virtual machine | About 10 minutes |
| Live system from virtual media on a physical server, until port 22 answers | More than 10 minutes, less than 30 |
| Firmware of a physical server at each start | Several minutes |

No time of a whole physical install is recorded. The old limit was about one hour for
the installer. 24 tries of 5 seconds for the first login are too few for a physical
server. Count time and not tries: a fast answer makes a number of tries short.

## The person in front of it

- A wait of 60 minutes ran under the name "prove the installation". The operator
  interrupted it twice, although nothing was wrong. Show each wait as a wait, with the
  time limit and the last sign of life.
- A failed Anaconda stops at a prompt of its console and stays on. Without a report of
  its own, only the time limit ends the wait.

## After a loss of power

The installer cannot tell it, so a wait for its report goes on for hours. Only the power
state shows it. One `Off` can also be a restart, so look twice, minutes apart.

The medium is still inserted, the machine is off or runs the installer again, the disk
is half written, and the system may already be [registered](satellite-registration.md).
Turn it off, take the medium out, and start again with a new host key and a new path.
