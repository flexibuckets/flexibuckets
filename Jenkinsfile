pipeline {
    agent any
    stages {
        stage('Build image') {
            steps {
                sh 'docker build -t flexibuckets-v2:phase3-test --build-arg VERSION=2.0.0-test .'
            }
        }
        stage('Test upgrade') {
            steps {
                sh 'bash scripts/test/upgrade.sh'
            }
        }
    }
}
