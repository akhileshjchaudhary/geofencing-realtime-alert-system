# How to Run This Project from the Zip File

This guide starts from a computer that has only the project zip file. It takes about 10 to 15 minutes, most of it waiting for downloads the first time.

## 1. Install two programs

| Program | Version | Download |
| --- | --- | --- |
| Docker Desktop | Any recent version | https://www.docker.com/products/docker-desktop/ |
| Node.js | 22 or later (LTS recommended) | https://nodejs.org/ |

You do **not** need to install Go, PostgreSQL or PostGIS, because Docker provides them.

On Windows, Docker Desktop may ask you to enable WSL 2 and restart. Accept this.

After installing, **open Docker Desktop and wait until it says it is running**. Then open a new terminal (PowerShell on Windows, Terminal on macOS or Linux) and check both programs:

```bash
docker --version
docker compose version
node --version
```

Each command should print a version number. You need an internet connection for the first run and for the map background.

## 2. Unzip the project

Extract the zip file to a folder, for example `D:\Projects\geofence`.

In the terminal, go to the folder that directly contains `docker-compose.yml`. If the zip created a nested folder, go into it.

```bash
cd D:\Projects\geofence
```

The folder should contain `backend`, `frontend`, `docker-compose.yml` and `.env.example`. Run `ls` to check.

## 3. Start the backend and database

Copy the settings file. This also replaces any `.env` that came in the zip, so that the default ports are used:

```bash
cp .env.example .env
```

Generate a private JWT secret in PowerShell:

```powershell
[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
```

Paste the generated value after `JWT_SECRET=` in `.env`. The backend requires this secret to enable account registration and login.
Keep `ALLOWED_ORIGINS=http://localhost:5173` in `.env` for local use. For deployments, replace it with the exact frontend origin; wildcard origins are not accepted because refresh tokens use credentialed HttpOnly cookies.

Start everything:

```bash
docker compose up -d --build
```

The first run downloads the base images and builds the backend, which can take several minutes. Later runs are much faster.

Open http://localhost:8080/health in a browser to check the backend. The first time you open the frontend, choose **Create an account**; afterward, sign in with that email and password.

The health endpoint should return something like:

```json
{"status":"ok","time_ns":"452264"}
```

If the page doesn't load yet, wait about 15 seconds and refresh.

## 4. Start the frontend

Open a **second terminal** in the same project folder, and run:

```bash
cd frontend
cp .env.example .env
npm install
npm run dev
```

Keep this terminal open. When Vite prints a `Local:` address, open it in your browser. It is normally http://localhost:5173.

The top-right corner of the page should show a green **Live** status.

## 5. Try it out

The **Get started** box on the left walks you through the first three steps:

1. Select **Draw a geofence on the map**. Enter a name and choose **Restricted zone**.
2. Click at least three corners on the map, select **Finish shape** at the top of the map, then **Create geofence**.
3. Select **Register a vehicle**, fill in the details and select **Register vehicle**.
4. Select **Move the vehicle on the map**, then click inside your zone. A notification appears straight away saying the vehicle entered it.
5. Open **Live alerts** and **History** to see the event.

Restricted zones alert on entry automatically. For other categories, add a rule on the **Alert rules** tab first.

## Stopping and restarting

To stop the frontend, press `Ctrl+C` in its terminal.

To stop the backend and database, run this in the project folder:

```bash
docker compose down
```

Your data is kept. To also **delete all data**, use `docker compose down -v`.

To run the project again later, make sure Docker Desktop is running, then repeat these two commands in separate terminals:

```bash
docker compose up -d
```

```bash
cd frontend
npm run dev
```

## Troubleshooting

| Problem | What to do |
| --- | --- |
| `docker` is not recognized | Close and reopen the terminal after installing Docker Desktop. |
| `Cannot connect to the Docker daemon`, or a similar pipe error on Windows | Open Docker Desktop and wait until it is running. |
| `port is already allocated` for 8080 | Another program is using the port. See [Using a different backend port](#using-a-different-backend-port). |
| The page says it can't reach the server, or stays on **Reconnecting…** | Check http://localhost:8080/health, then check `frontend/.env` has the right `VITE_API_URL`. Restart `npm run dev` after changing that file. |
| The backend doesn't respond | Run `docker compose ps` to check both services are up, and `docker compose logs api` to see errors. |
| The map background is grey | The map images come from OpenStreetMap, so check your internet connection. |
| `npm` fails or complains about the Node version | Install Node.js 22 or later, reopen the terminal, then run `npm install` again. |
| `no configuration file provided` | You are in the wrong folder. Go to the one containing `docker-compose.yml`. |

### Using a different backend port

To use port 8090, for example:

1. In `.env` in the project folder, set `API_PORT=8090`.
2. Run `docker compose up -d`.
3. In `frontend/.env`, set `VITE_API_URL=http://localhost:8090`.
4. Restart `npm run dev`.

## Running the tests (optional)

Frontend tests, from the `frontend` folder:

```bash
npm test
```

Backend tests use Docker, so Go isn't needed. See the **Tests** section of [SETUP.md](SETUP.md).
