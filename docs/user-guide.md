# User guide

This guide is for people who use vuldeploy in the browser to deploy and
attack labs. The **Docs** page in the app has a short version.

## Key terms

| Term | Meaning |
|---|---|
| Environment | One vulnerable setup from Vulhub, such as `tomcat/CVE-2017-12615`. The **Catalog** lists them with a stable ID. |
| Lab | An environment you deployed. It runs as one or more containers. |
| Range | Your own isolated Docker network, named `vdu-<your username>`. Your labs run there. Admins share the `vuldeploy` range. |
| Mystery lab | A random lab under a codename, such as `mystery-1a2b`, for practice without hints. |
| Job | A deploy or other long action, running in the background. |

## Quick start

1. Log in with the account your admin gave you.
2. Open **Catalog**, search for an environment (by name, app, CVE or ID) and
   click **Deploy**. New to this? The empty Dashboard suggests a few
   starter labs.
3. Follow the deploy on **Jobs**. The first deploy of an environment
   downloads its images, so it takes longest.
4. On the **Dashboard**, find your lab's card. It lists each service's IP,
   port and DNS name. Click an address to copy it.
5. Click **Guide** on the card to read the walkthrough. Addresses in it are
   rewritten to your lab's.
6. Attack the lab from a machine on your range (see next section).
7. Open the environment and click **Mark solved**.

## Reaching your labs

Your labs have no ports on the server and no internet access. They are only
reachable from a machine attached to your range network, usually an attack
box your admin set up for you. From there:

- use the IP and port on the lab's card, such as `10.250.16.3:8080`;
- or the lab's name: the main service answers to the lab's alias (such as
  `tomcat-cve-2017-12615`), and every service with ports to
  `<service>.<alias>`.

**Copy hosts** on the Dashboard copies `/etc/hosts` lines for your running
labs, for tools that do not use Docker's DNS.

A lab that does not answer is usually still starting. Wait a few seconds,
then check **Logs**.

## Deploy labs

- **One lab:** click **Deploy** in the catalog row, or in the environment's
  panel.
- **Several labs:** tick the boxes in the catalog, then click **Deploy** in
  the bar at the bottom. Each one counts towards your lab limit.
- A greyed-out **Deploy** button means the environment needs weakened
  isolation (privileged mode, host access and the like). Only admins can
  deploy it. The panel lists the reasons.
- An environment you already have shows **My labs** instead of **Deploy**.

Deploys run as jobs. You can leave the page; the job keeps running.

## Use the catalog

- Search matches words in the ID, path, name, app, CVE and tags.
- Narrow the list by category, or by **Deployed**, **Favorites**,
  **Unsolved**, **Solved**, **New** (added by the last Vulhub update) or
  **Notes**.
- Click a row to open its panel:
  - **Walkthrough**: Vulhub's README. Tick **original addresses** to see it
    unchanged.
  - **Notes**: your private notes, saved as you type.
  - **Services**: the containers, images and ports.
  - **Favorite** and **Mark solved**.

## Manage labs

Each lab card on the Dashboard has these actions:

| Action | What it does |
|---|---|
| **Start** / **Stop** | Start or stop the lab. Its data is kept. A stopped lab does not count towards your limit. |
| **Reset** | Delete the lab with its data and deploy it again from scratch. Use it when a lab is broken or you want a clean start. |
| **Logs** | Show what the lab's containers print. Choose a service and how many lines; tick **follow** to refresh every few seconds. |
| **Extend** | Set the lab to expire a number of hours from now. |
| **Guide** | Open the walkthrough. Mystery labs have **Reveal** instead. |
| Bin icon | Remove the lab and its data. |

**Stop all** stops every running lab on your range; **Remove all** deletes
every lab.

The lab's state is shown by its dot: running, partial (some containers
stopped) or stopped.

## Expiry

Your labs expire after a set time (8 hours by default; see **Account**).
The card counts down, and ten minutes before the end you get a warning.

When a lab expires it is stopped, or removed if your admin chose that. A
stopped, expired lab keeps its data: click **Start** to use it again, and
it gets a fresh lifetime. **Reset** also starts a fresh lifetime.

**Extend** sets the expiry to a number of hours from now, at most your lab
lifetime. For example, with an 8-hour lifetime you can extend to at most 8
hours from now.

## Mystery labs

On **Practice**:

1. Choose a category, or any, and how many labs.
2. Click **Deploy mystery lab**.
3. Each lab appears under a codename such as `mystery-1a2b`. You see only
   its addresses and open ports; service names, images and logs prefixes are
   hidden.
4. Find out what it is and exploit it.
5. Click **Reveal** to see which environment it was, then open its
   walkthrough. Revealing is recorded in your history.

Mystery labs follow the same limits and expiry as other labs. Environments
that cannot start, or need weakened isolation, are skipped and replaced.

**Pick one for me** opens a random environment you have not solved, with its
walkthrough.

## Progress and notes

**Progress** shows how many environments you have solved, overall and by
category, your favorites, and your history: your logins and actions.

Notes and favorites are private to you.

## Limits

Your exact limits are on **Account**. The defaults are:

| Limit | Default |
|---|---|
| Labs running at once (stopped labs do not count) | 3 |
| Memory per container | 2 GB, no swap |
| CPU per container | 1 |
| Processes per container | 512 |
| Lab lifetime | 8 hours |
| Internet access for labs | none |
| Jobs queued or running at once | 5 |
| Mystery labs per deploy | 10 (the page offers up to 5) |
| Environments per deploy | 50 |

You also cannot deploy while the server is low on memory. Try again later,
or remove a lab.

## Jobs

**Jobs** shows your deploys, resets and other long actions with their live
output. Open one to read it, **Copy output** to share it with an admin, or
**Cancel** to stop it. Your jobs run one at a time, in order. Jobs are
cleared when vuldeploy restarts. A lab that had already started when you
cancelled its deploy stays on the dashboard, with its expiry, so you can
read its logs or remove it.

## Account and sessions

**Account** shows your range, your limits, and your sessions (each browser
where you are logged in).

- **Change password**: your password must be 12 to 72 characters, not a common password and not containing the username. Changing
  it logs you out everywhere else; you stay logged in here.
- **Log out other sessions** ends every session except this one.
- A session ends after 12 hours without use (your admin can change this),
  and 7 days after you logged in.
- Five wrong passwords within 15 minutes lock your account from that
  address for 15 minutes. Logins from other addresses are not affected.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| <kbd>Ctrl</kbd> <kbd>K</kbd> | Jump to any page, environment, CVE or lab. |
| <kbd>/</kbd> | Search the catalog. |
| <kbd>Enter</kbd> | In the catalog search, open the only result. |
| <kbd>Esc</kbd> | Close a panel or dialog. |

## When something goes wrong

See [troubleshooting.md](troubleshooting.md#for-users).
