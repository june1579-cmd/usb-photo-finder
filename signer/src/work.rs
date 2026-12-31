//! 시킨 일들: 로그인, 허가 새로 받기, 다시 서명해 넣기

use std::{path::{Path, PathBuf}, sync::Arc};

use base64::prelude::*;
use idevice::{provider::UsbmuxdProvider, usbmuxd::{Connection, UsbmuxdAddr, UsbmuxdConnection}};
use isideload::{
    anisette::{AnisetteDataGenerator, AnisetteProvider},
    auth::{apple_account::{AppleAccount, TwoFactorCallbackParams, TwoFactorCallbackResponse}, grandslam::GrandSlam},
    dev::{
        app_groups::AppGroupsApi, app_ids::AppIdsApi, certificates::DevelopmentCertificate, developer_session::DeveloperSession, devices::DevicesApi,
        teams::{DeveloperTeam, TeamsApi},
    },
    sideload::{SideloaderBuilder, builder::{ExtensionsBehavior, ExtensionsBehaviorSelection, MaxCertsBehavior}, install::install_app},
    util::callbacks::ExtensionsBehaviorCallbackBox,
};
use rootcause::prelude::*;
use serde::Deserialize;
use serde_json::{Value, json};
use tokio::sync::RwLock;

use crate::{Talk, fail::{Done, Fail, Mark, phone}, servers::{FAMILIES, Family, Servers, family}, vault::{Session, keys}};

pub fn status() -> Done<Value> {
    Ok(match Session::open() {
        Ok(s) => json!({"email": s.shown(), "team": s.team, "until": s.expiry}),
        Err(_) => json!({}),
    })
}

pub fn logout() -> Done<Value> {
    Session::forget()?;
    Ok(json!({}))
}

// ---------------------------------------------------------------- 로그인

/// 확인 번호를 묻는 말에 무브박스가 하는 대답
#[derive(Deserialize, Default)]
#[serde(default)]
struct Reply {
    code: String,
    sms: Option<u32>,
    devices: bool,
    again: bool,
}

pub async fn login(email: &str, password: &str, team: &str, talk: Arc<Talk>) -> Done<Value> {
    let email = email.trim().to_lowercase();
    if email.is_empty() || password.is_empty() {
        return Err(Fail::new("password", "계정이나 암호가 비어 있음"));
    }
    let mut last = Fail::new("net", "");
    for f in &FAMILIES {
        for _ in 0..8 { // Apple 이 새 번호를 받아 주지 않으면 버리고 다시 만든다. 암호를 보내기 전에 거절하므로 계정이 잠기지 않는다
            match attempt(&email, password, team, f, talk.clone()).await {
                Ok(s) => {
                    s.save()?;
                    return Ok(json!({"email": s.shown(), "team": s.team, "until": s.expiry, "lasts": s.duration}));
                }
                Err(e) if e.kind == "computer" => {
                    Servers::forget(f);
                    last = e;
                }
                Err(e) if e.kind == "net" => {
                    last = e;
                    break;
                }
                Err(e) => return Err(e),
            }
        }
    }
    Err(last)
}

async fn attempt(email: &str, password: &str, team: &str, of: &'static Family, talk: Arc<Talk>) -> Done<Session> {
    let ask = move |p: TwoFactorCallbackParams| {
        let talk = talk.clone();
        async move {
            let numbers: Vec<_> = p.numbers.iter().map(|n| json!({"id": n.id, "text": n.number_with_dial_code})).collect();
            talk.say(json!({"ask": "code", "sms": p.sms, "choose": p.unknown, "numbers": numbers, "wrong": p.last_error}));
            let Some(r) = talk.hear::<Reply>().await else { return Err(report!(Mark("stop")).into_dynamic()) };
            Ok(match r {
                Reply { sms: Some(id), .. } => TwoFactorCallbackResponse::SendSms(id),
                Reply { devices: true, .. } => TwoFactorCallbackResponse::SendToDevices,
                Reply { again: true, .. } => TwoFactorCallbackResponse::ResendCode,
                Reply { code, .. } if !code.is_empty() => TwoFactorCallbackResponse::SubmitCode(code),
                _ => return Err(report!(Mark("stop")).into_dynamic()),
            })
        }
    };
    let mut account = AppleAccount::builder(email).anisette_provider(Servers::open(of, true)?).login(password, ask).await?;
    let mut dev = DeveloperSession::from_account(&mut account).await?;
    let team = choose(&mut dev, team).await?;
    Ok(Session { email: email.into(), adsid: dev.adsid.clone(), token: dev.token.token.clone(), duration: dev.token.duration, expiry: dev.token.expiry, family: of.name.into(), team: team.team_id })
}

/// 앱을 서명할 팀을 고른다. 지금 아이폰에 든 앱을 넣은 팀이 정해져 있으면 그 팀이어야 한다.
async fn choose(dev: &mut DeveloperSession, want: &str) -> Done<DeveloperTeam> {
    let all = dev.list_teams().await?;
    if want.is_empty() {
        return all.into_iter().next().ok_or_else(|| Fail::new("apple", "이 계정에 팀이 없음"));
    }
    all.into_iter().find(|t| t.team_id == want).ok_or_else(|| Fail::new("team", "앱을 넣은 계정이 아님"))
}

async fn session() -> Done<(Session, DeveloperSession)> {
    let s = Session::open()?;
    let servers = Servers::open(family(&s.family), false)?;
    let gs = Arc::new(GrandSlam::new(servers.get_client_info().await?, false, None).await?);
    let token = isideload::auth::apple_account::AppToken { token: s.token.clone(), duration: s.duration, expiry: s.expiry };
    let dev = DeveloperSession::new(token, s.adsid.clone(), gs, AnisetteDataGenerator::new(Arc::new(RwLock::new(servers))));
    Ok((s, dev))
}

// ---------------------------------------------------------------- 허가 새로 받기

/// 이 앱의 허가를 새로 받는다. 앱을 서명해 넣을 때와 똑같이 앱 번호와 앱 그룹을 갖춰 놓고 받아야, 이미 들어 있는 앱의 서명과 맞는다.
pub async fn renew(app: &str, name: &str, udid: &str, device: &str) -> Done<Value> {
    let (s, mut dev) = session().await?;
    let mine = app.rsplit('.').next().unwrap_or("");
    let team = choose(&mut dev, if mine.len() == 10 { mine } else { &s.team }).await?;
    dev.ensure_device_registered(&team, device, udid, None).await?;
    let known = dev.list_app_ids(&team, None).await?;
    let mut id = match known.app_ids.into_iter().find(|a| a.identifier == app) {
        Some(id) => id,
        None => dev.add_app_id(&team, name, app, None).await?, // 무료 계정의 앱 번호는 7일이면 없어진다
    };
    let group = dev.ensure_app_group(&team, name, &format!("group.{app}"), None).await?;
    id.ensure_group_feature(&mut dev, &team).await?;
    dev.assign_app_group(&team, &group, &id, None).await?;
    let p = dev.download_team_provisioning_profile(&team, &id, None).await?;
    Ok(json!({"permit": BASE64_STANDARD.encode(p.encoded_profile.as_ref())}))
}

// ---------------------------------------------------------------- 앱 넣기

pub async fn install(ipa: PathBuf, udid: &str, device: &str, team: &str, replace: bool, talk: Arc<Talk>) -> Done<Value> {
    let usb = cable(udid).await?; // 케이블이 없으면 Apple 에 묻기 전에 그만둔다
    let (s, mut dev) = session().await?;
    let team = choose(&mut dev, if team.is_empty() { &s.team } else { team }).await?;
    dev.ensure_device_registered(&team, device, udid, None).await?;
    let (vault, by) = keys(&s.email)?;
    tracing::info!("서명 인증서의 이름표: {by}");
    let full = move |all: Vec<DevelopmentCertificate>| async move { // 인증서 자리가 없다. 무브박스와 iloader 가 만든 것만, 사용자가 좋다고 했을 때만 버린다
        let old: Vec<String> = all.iter().filter(|c| matches!(c.machine_name.as_deref(), Some("MoveBox" | "iloader"))).filter_map(|c| c.serial_number.clone()).collect();
        Ok::<_, Report>(if replace && !old.is_empty() { Some(old) } else { None })
    };
    let mut side = SideloaderBuilder::<_, ExtensionsBehaviorCallbackBox>::new(dev, s.email.clone())
        .machine_name(by.into())
        .storage(Box::new(vault))
        .extensions_behavior(ExtensionsBehaviorSelection::Fixed(ExtensionsBehavior::ReuseMain))
        .max_certs_behavior(MaxCertsBehavior::Prompt(full))
        .build();
    let t = talk.clone();
    let step = move |p: f32| {
        t.say(json!({"progress": p}));
        std::future::ready(())
    };
    let (app, _) = side.sign_app(ipa, Some(team), Some(step), None, Some(udid)).await?;
    talk.say(json!({"progress": 0.55}));
    let r = send(&usb, &app, talk, 0.55).await;
    if let Some(dir) = app.parent().and_then(Path::parent).filter(|d| d.to_string_lossy().ends_with("_extracted")) {
        let _ = std::fs::remove_dir_all(dir); // 풀어 둔 앱
    }
    r.map(|_| json!({}))
}

pub async fn put(app: &Path, udid: &str, talk: Arc<Talk>, from: f64) -> Done<()> {
    send(&cable(udid).await?, app, talk, from).await
}

async fn send(usb: &UsbmuxdProvider, app: &Path, talk: Arc<Talk>, from: f64) -> Done<()> {
    let said = std::sync::Mutex::new(0);
    install_app(usb, app, |p| {
        let mut last = said.lock().unwrap_or_else(|e| e.into_inner());
        if p > *last {
            *last = p;
            talk.say(json!({"progress": from + (1.0 - from) * p as f64 / 100.0}));
        }
    })
    .await?;
    Ok(())
}

/// 케이블로 꽂힌 그 아이폰
async fn cable(udid: &str) -> Done<UsbmuxdProvider> {
    let no = |e: idevice::IdeviceError| Fail::new(phone(&format!("{e:?}")), format!("{e} {e:?}"));
    let addr = UsbmuxdAddr::from_env_var().map_err(|e| Fail::new("phone", e.to_string()))?;
    let mut mux: UsbmuxdConnection = addr.connect(1).await.map_err(no)?;
    let all = mux.get_devices().await.map_err(no)?;
    let one = all.iter().find(|d| d.udid == udid && matches!(d.connection_type, Connection::Usb)).ok_or_else(|| Fail::new("cable", "케이블로 꽂혀 있지 않음"))?;
    Ok(one.to_provider(addr, "MoveBox"))
}
